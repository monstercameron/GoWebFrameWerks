//go:build !js || !wasm

package replay

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// EnvArtifactDir names the directory that failing replays write their artifacts
// to. `fw test` sets it per run, so `fw_test_failures` can find them. Without
// it, artifacts go to <module>/.fw/test-artifacts.
const EnvArtifactDir = "FW_TEST_ARTIFACTS"

// Artifact file names written for a failing replay.
const (
	// ArtifactFailure is failure.json: the steps, the first divergence and the final hashes.
	ArtifactFailure = "failure.json"
	// ArtifactDOM is dom.html: the final serialized DOM, redacted.
	ArtifactDOM = "dom.html"
	// ArtifactSession is session.fwreplay.json: the session stamped with this run's
	// hashes, so fw_replay_run reproduces the failure. Sensitive step values are redacted.
	ArtifactSession = "session.fwreplay.json"
)

// FailureReport is the content of ArtifactFailure.
type FailureReport struct {
	Test         string      `json:"test"`
	Error        string      `json:"error,omitempty"`
	Divergence   *Divergence `json:"divergence,omitempty"`
	FinalDOMHash string      `json:"finalDOMHash"`
	Steps        []StepTrace `json:"steps"`
}

// runSeq numbers the replays of each test, so a test that replays twice keeps
// both runs' artifacts (run-1, run-2, ...).
var runSeq sync.Map // test name -> *int

func nextRunNumber(name string) int {
	v, _ := runSeq.LoadOrStore(name, new(int))
	p := v.(*int)
	runSeq.Store(name, p)
	mu.Lock()
	defer mu.Unlock()
	*p++
	return *p
}

var mu sync.Mutex

// registerFailureArtifacts writes the artifacts of this run if the test fails
// after Run returns. It runs in t.Cleanup, so a later assertion counts too.
func registerFailureArtifacts(t testing.TB, s Session, res ReplayResult) {
	n := nextRunNumber(t.Name())
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		dir := filepath.Join(artifactRoot(), sanitizeArtifactName(t.Name()), fmt.Sprintf("run-%d", n))
		if err := writeArtifactsTo(dir, t.Name(), s, res); err != nil {
			t.Logf("replay: writing failure artifacts: %v", err)
		}
	})
}

// artifactRoot is the directory failing replays write under: EnvArtifactDir,
// or <module>/.fw/test-artifacts when it is not set.
func artifactRoot() string {
	if root := os.Getenv(EnvArtifactDir); root != "" {
		return root
	}
	return filepath.Join(moduleRoot(), ".fw", "test-artifacts")
}

// WriteFailureArtifacts writes the artifacts of a replay run for test name into
// dir (or the default directory when dir is empty) and returns that directory.
// It is what a failing Run does on cleanup; tests and tools can call it directly.
func WriteFailureArtifacts(name string, s Session, res ReplayResult, dir string) (string, error) {
	if dir == "" {
		dir = artifactRoot()
	}
	dir = filepath.Join(dir, sanitizeArtifactName(name))
	return dir, writeArtifactsTo(dir, name, s, res)
}

// writeArtifactsTo writes the three artifact files of one replay run into dir.
func writeArtifactsTo(dir, name string, s Session, res ReplayResult) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	policy := DefaultRedactPolicy()

	fr := FailureReport{
		Test:         name,
		Divergence:   res.Divergence,
		FinalDOMHash: res.FinalDOMHash,
		Steps:        res.Trace,
	}
	if fr.Steps == nil {
		fr.Steps = []StepTrace{}
	}
	if res.Error != nil {
		fr.Error = RedactString(res.Error.Error(), policy)
	}
	if err := writeArtifactJSON(filepath.Join(dir, ArtifactFailure), fr); err != nil {
		return err
	}
	if res.FinalHTML != "" {
		if err := os.WriteFile(filepath.Join(dir, ArtifactDOM), []byte(RedactString(res.FinalHTML, policy)), 0o600); err != nil {
			return err
		}
	}
	if len(res.Trace) == len(s.Steps) {
		stamped, err := Stamp(s, res, true)
		if err != nil {
			return err
		}
		for i := range stamped.Steps {
			if isSensitiveKeyName(firstNonEmpty(stamped.Steps[i].Selector, stamped.Steps[i].Target), policy) {
				stamped.Steps[i].Value = "[REDACTED]"
			}
		}
		raw, err := EncodeJSON(stamped)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, ArtifactSession), raw, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func writeArtifactJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", filepath.Base(path), err)
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}

// sanitizeArtifactName turns a test name into one safe path element.
func sanitizeArtifactName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" || out == "." || out == ".." {
		return "replay"
	}
	return out
}

// moduleRoot returns the directory holding the nearest go.mod above the working
// directory, or the working directory when there is none.
func moduleRoot() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	for dir := wd; ; {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return wd
		}
		dir = parent
	}
}
