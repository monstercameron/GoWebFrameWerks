package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/tools"
)

// testRunRecordName is the file a finished fw_test_run writes into its artifact
// directory, so fw_test_failures can report the lanes of that run.
const testRunRecordName = "run.json"

var testRunIDPattern = regexp.MustCompile(`^run-[0-9a-f]{16}$`)

// newTestRunDir returns a fresh run ID and its artifact directory under the project.
func (s *Server) newTestRunDir() (string, string) {
	var b [8]byte
	_, _ = rand.Read(b[:])
	id := "run-" + hex.EncodeToString(b[:])
	return id, filepath.Join(s.opts.ProjectDir, ".fw", "test-artifacts", id)
}

func writeTestRunRecord(dir string, rep tools.TestRunResult) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, testRunRecordName), append(raw, '\n'), 0o600)
}

// testFailure is one failing testkit test: what fw_test_failures returns for it.
type testFailure struct {
	Test         string            `json:"test"`
	Error        string            `json:"error,omitempty"`
	Divergence   json.RawMessage   `json:"divergence,omitempty"`
	FinalDOMHash string            `json:"finalDOMHash,omitempty"`
	StepCount    int               `json:"stepCount"`
	Artifacts    map[string]string `json:"artifacts"`
}

// failureFile is the part of a replay failure.json that fw_test_failures reads.
type failureFile struct {
	Test         string            `json:"test"`
	Error        string            `json:"error"`
	Divergence   json.RawMessage   `json:"divergence"`
	FinalDOMHash string            `json:"finalDOMHash"`
	Steps        []json.RawMessage `json:"steps"`
}

func (s *Server) registerTestFailuresTool() {
	s.registerTool(toolDef{
		Name:        "fw_test_failures",
		Description: "Return the structured failures of a finished fw_test_run: the failed lanes with their diagnostics, and each failing testkit test with its error, the first divergence, and the paths of its dom.html, session.fwreplay.json and failure.json. Reproduce a failure with fw_replay_run on the session",
		InputSchema: objSchema(map[string]any{
			"runId": strProp("runId returned by fw_test_run"),
		}, "runId"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			id, _ := args["runId"].(string)
			if !testRunIDPattern.MatchString(id) {
				return toolErr("FW-MCP-INVALID-PARAMS", fmt.Sprintf("invalid runId %q", id), "Pass the runId that fw_test_run returned.", false, nil), nil
			}
			dir := filepath.Join(s.opts.ProjectDir, ".fw", "test-artifacts", id)
			raw, err := os.ReadFile(filepath.Join(dir, testRunRecordName))
			if err != nil {
				return toolErr("FW-MCP-NOT-FOUND", "no finished run "+id, "Check the runId, or wait for the async job to finish.", false, nil), nil
			}
			var rec tools.TestRunResult
			if err := json.Unmarshal(raw, &rec); err != nil {
				return toolErr("FW-MCP-TEST-RUN", "decode run record: "+err.Error(), "", false, nil), nil
			}
			failedLanes := []tools.LaneResult{}
			for _, l := range rec.Lanes {
				if !l.OK && !l.Skipped {
					for i := range l.Diagnostics {
						l.Diagnostics[i].Message = telemetry.RedactText(l.Diagnostics[i].Message)
					}
					failedLanes = append(failedLanes, l)
				}
			}
			failures, err := s.readTestFailures(dir)
			if err != nil {
				return toolErr("FW-MCP-TEST-RUN", err.Error(), "", false, nil), nil
			}
			return toolOK(id, map[string]any{
				"runId":       id,
				"ok":          rec.OK,
				"failedLanes": failedLanes,
				"failures":    failures,
			}), nil
		},
	})
}

// readTestFailures reads the replay failure artifacts under dir, one directory
// per failing test. It reads only the three files a replay writes.
func (s *Server) readTestFailures(dir string) ([]testFailure, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []testFailure
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		runs, _ := os.ReadDir(filepath.Join(dir, e.Name()))
		for _, r := range runs {
			if !r.IsDir() || !strings.HasPrefix(r.Name(), "run-") {
				continue
			}
			rel := filepath.Join(".fw", "test-artifacts", filepath.Base(dir), e.Name(), r.Name())
			f, ok := readOneFailure(filepath.Join(dir, e.Name(), r.Name()), rel)
			if ok {
				out = append(out, f)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Test < out[j].Test })
	return out, nil
}

func readOneFailure(absDir, relDir string) (testFailure, bool) {
	raw, err := os.ReadFile(filepath.Join(absDir, "failure.json"))
	if err != nil {
		return testFailure{}, false
	}
	var ff failureFile
	if err := json.Unmarshal(raw, &ff); err != nil {
		return testFailure{}, false
	}
	test := ff.Test
	if test == "" {
		// A managed run names its test by its directory, tests/replay/<name>.
		test = filepath.Base(filepath.Dir(absDir))
	}
	f := testFailure{
		Test:         test,
		Error:        telemetry.RedactText(ff.Error),
		FinalDOMHash: ff.FinalDOMHash,
		StepCount:    len(ff.Steps),
		Artifacts:    map[string]string{"failure": filepath.ToSlash(filepath.Join(relDir, "failure.json"))},
	}
	if len(ff.Divergence) > 0 && string(ff.Divergence) != "null" {
		f.Divergence = ff.Divergence
	}
	for name, file := range map[string]string{
		"dom": "dom.html", "session": managedSessionFile, "snapshot": "snapshot.json",
		"console": "console.json", "network": "network.json", "screenshot": "screenshot.png", "metrics": "metrics.json",
	} {
		if _, err := os.Stat(filepath.Join(absDir, file)); err == nil {
			f.Artifacts[name] = filepath.ToSlash(filepath.Join(relDir, file))
		}
	}
	return f, true
}
