package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const replayFormatVersion = 1

type replayStep struct {
	Seq      int               `json:"seq"`
	OffsetMs int64             `json:"offsetMs"`
	Kind     string            `json:"kind"`
	Selector string            `json:"selector,omitempty"`
	Value    string            `json:"value,omitempty"`
	Target   string            `json:"target,omitempty"`
	Meta     map[string]string `json:"meta,omitempty"`
}

type replaySession struct {
	FormatVersion   int          `json:"formatVersion"`
	AppVersion      string       `json:"appVersion,omitempty"`
	InitialURL      string       `json:"initialURL"`
	InitialLocale   string       `json:"initialLocale,omitempty"`
	Seed            int64        `json:"seed,omitempty"`
	Steps           []replayStep `json:"steps"`
	ExpectedError   string       `json:"expectedError,omitempty"`
	ExpectedDOMHash string       `json:"expectedDOMHash,omitempty"`
}

func (s *Server) registerReplayTools() {
	s.registerTool(toolDef{
		Name:        "fw_replay_inspect",
		Description: "Validate and inspect a project-scoped .fwreplay.json bug-report session",
		InputSchema: objSchema(map[string]any{
			"path": strProp("Project-scoped path to a .fwreplay.json session file"),
		}, "path"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			rawPath, _ := args["path"].(string)
			if strings.TrimSpace(rawPath) == "" {
				return toolErr("FW-MCP-REPLAY-INVALID", "path is required", "Provide a project-scoped .fwreplay.json path.", false, nil), nil
			}

			raw, errRes := s.readProjectReplayFile(rawPath)
			if errRes != nil {
				return *errRes, nil
			}

			sess, err := decodeReplaySession(raw)
			if err != nil {
				return toolErr("FW-MCP-REPLAY-DECODE", err.Error(), "Ensure the file contains a valid .fwreplay.json session.", false, nil), nil
			}

			steps := sess.Steps
			if steps == nil {
				steps = []replayStep{}
			}
			return toolOK(sha256Revision(raw), map[string]any{
				"formatVersion":   sess.FormatVersion,
				"appVersion":      sess.AppVersion,
				"initialURL":      sess.InitialURL,
				"initialLocale":   sess.InitialLocale,
				"seed":            sess.Seed,
				"stepCount":       len(steps),
				"steps":           steps,
				"expectedError":   sess.ExpectedError,
				"expectedDOMHash": sess.ExpectedDOMHash,
			}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_replay_to_test",
		Description: "Generate a formatted Go testkit regression test from a .fwreplay.json file or inline sessionJson (read-only preview)",
		InputSchema: objSchema(map[string]any{
			"path":        strProp("Project-scoped path to a .fwreplay.json session file (optional if sessionJson is set)"),
			"sessionJson": strProp("Inline .fwreplay.json session JSON payload (optional if path is set)"),
			"packageName": strProp("Go package name for the generated regression test (default app_test)"),
			"testName":    strProp("Go test function name (default TestReplayRegression)"),
		}),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			rawPath, _ := args["path"].(string)
			inlineJSON, _ := args["sessionJson"].(string)
			packageName, _ := args["packageName"].(string)
			testName, _ := args["testName"].(string)

			var raw []byte
			switch {
			case strings.TrimSpace(rawPath) != "":
				var errRes *mcpToolCallResult
				raw, errRes = s.readProjectReplayFile(rawPath)
				if errRes != nil {
					return *errRes, nil
				}
			case strings.TrimSpace(inlineJSON) != "":
				raw = []byte(inlineJSON)
			default:
				return toolErr("FW-MCP-REPLAY-INVALID", "either path or sessionJson is required", "Pass a project-scoped .fwreplay.json path or inline sessionJson.", false, nil), nil
			}

			sess, err := decodeReplaySession(raw)
			if err != nil {
				return toolErr("FW-MCP-REPLAY-DECODE", err.Error(), "Ensure the session payload is valid .fwreplay.json.", false, nil), nil
			}

			code, err := renderReplayRegressionTest(packageName, testName, sess)
			if err != nil {
				return toolErr("FW-MCP-REPLAY-FORMAT", err.Error(), "", false, nil), nil
			}

			return toolOK(sha256Revision([]byte(code)), map[string]any{
				"goTestCode": code,
				"stepCount":  len(sess.Steps),
			}), nil
		},
	})
}

func (s *Server) readProjectReplayFile(rawPath string) ([]byte, *mcpToolCallResult) {
	_, relPath, err := s.resolveProjectPath(rawPath)
	if err != nil {
		res := toolErr("FW-MCP-REPLAY-PATH", err.Error(), "Use a .fwreplay.json path inside the project directory.", false, nil)
		return nil, &res
	}
	slashRel := filepath.ToSlash(relPath)
	if !strings.HasSuffix(strings.ToLower(slashRel), ".fwreplay.json") {
		res := toolErr("FW-MCP-REPLAY-PATH", fmt.Sprintf("replay file %q must end with .fwreplay.json", slashRel), "Provide a project-scoped .fwreplay.json file.", false, nil)
		return nil, &res
	}
	raw, err := s.readRootFile(slashRel)
	if err != nil {
		res := toolErr("FW-MCP-REPLAY-READ", err.Error(), "Verify the .fwreplay.json file exists inside the project directory.", false, nil)
		return nil, &res
	}
	return raw, nil
}

func decodeReplaySession(raw []byte) (replaySession, error) {
	var sess replaySession
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if err := dec.Decode(&sess); err != nil {
		return replaySession{}, fmt.Errorf("decode replay session: %w", err)
	}
	if dec.More() {
		return replaySession{}, errors.New("unexpected trailing data in replay session JSON")
	}
	var trailing any
	if err := dec.Decode(&trailing); err == nil {
		return replaySession{}, errors.New("unexpected trailing JSON value in replay session")
	}
	if sess.FormatVersion == 0 {
		sess.FormatVersion = replayFormatVersion
	}
	if sess.FormatVersion < 1 || sess.FormatVersion > replayFormatVersion {
		return replaySession{}, fmt.Errorf("unsupported replay formatVersion %d", sess.FormatVersion)
	}
	if sess.InitialURL == "" {
		sess.InitialURL = "/"
	}
	return sess, nil
}

func renderReplayRegressionTest(packageName, testName string, sess replaySession) (string, error) {
	pkg := sanitizePackageName(packageName)
	fnName := sanitizeTestName(testName, "ReplayRegression")

	initialURL := sess.InitialURL
	if initialURL == "" {
		initialURL = "/"
	}

	needsTime := false
	for _, st := range sess.Steps {
		if st.Kind == "timer_advance" {
			needsTime = true
			break
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	b.WriteString("import (\n")
	b.WriteString("\t\"testing\"\n")
	if needsTime {
		b.WriteString("\t\"time\"\n")
	}
	b.WriteString("\n\t\"github.com/monstercameron/GoWebFrameWerks/testkit\"\n")
	b.WriteString(")\n\n")

	fmt.Fprintf(&b, "// %s reproduces a recorded replay session (format v%d).\n", fnName, sess.FormatVersion)
	fmt.Fprintf(&b, "func %s(t *testing.T) {\n", fnName)
	if sess.InitialLocale != "" {
		fmt.Fprintf(&b, "\tenv := testkit.New(t, testkit.InitialURL(%q), testkit.WithLocale(%q))\n", initialURL, sess.InitialLocale)
	} else {
		fmt.Fprintf(&b, "\tenv := testkit.New(t, testkit.InitialURL(%q))\n", initialURL)
	}
	fmt.Fprintf(&b, "\tdom := env.HydrateSSR(%q)\n\n", initialURL)

	for _, st := range sess.Steps {
		switch st.Kind {
		case "click":
			fmt.Fprintf(&b, "\t%s.Click()\n", renderReplaySelector(st.Selector, st.Target))
			b.WriteString("\tenv.Flush()\n")
		case "input":
			fmt.Fprintf(&b, "\t%s.Input(%q)\n", renderReplaySelector(st.Selector, st.Target), st.Value)
			b.WriteString("\tenv.Flush()\n")
		case "submit":
			sel := st.Selector
			if sel == "" {
				sel = st.Target
			}
			if sel == "" {
				b.WriteString("\tdom.ByRole(\"form\").Submit()\n")
			} else {
				fmt.Fprintf(&b, "\t%s.Submit()\n", renderReplaySelector(st.Selector, st.Target))
			}
			b.WriteString("\tenv.Flush()\n")
		case "navigate":
			target := st.Target
			if target == "" {
				target = st.Value
			}
			if target == "" {
				target = "/"
			}
			fmt.Fprintf(&b, "\tdom = env.HydrateSSR(%q)\n", target)
			b.WriteString("\tenv.Flush()\n")
		case "timer_advance":
			ms := parseReplayDurationMs(st.Value, st.OffsetMs)
			fmt.Fprintf(&b, "\tenv.Clock().Advance(%d * time.Millisecond)\n", ms)
			b.WriteString("\tenv.Flush()\n")
		case "online":
			fmt.Fprintf(&b, "\tenv.SetOnline(%t)\n", parseReplayBool(st.Value, true))
		case "reduced_motion":
			fmt.Fprintf(&b, "\tenv.SetReducedMotion(%t)\n", parseReplayBool(st.Value, false))
		case "signal_set":
			fmt.Fprintf(&b, "\t// Signal update: %s = %s\n", sanitizeReplayComment(st.Target), sanitizeReplayComment(st.Value))
			b.WriteString("\tenv.Flush()\n")
		case "rpc_response":
			fmt.Fprintf(&b, "\t// RPC response: %s -> %s\n", sanitizeReplayComment(st.Target), sanitizeReplayComment(st.Value))
			b.WriteString("\tenv.Flush()\n")
		}
	}

	if sess.ExpectedDOMHash != "" {
		fmt.Fprintf(&b, "\n\t// Expected final DOM hash: %s\n", sanitizeReplayComment(sess.ExpectedDOMHash))
	}
	if sess.ExpectedError != "" {
		fmt.Fprintf(&b, "\t// Expected error: %s\n", sanitizeReplayComment(sess.ExpectedError))
	}

	b.WriteString("\n\t_ = dom.HTML()\n")
	b.WriteString("\tenv.Flush()\n")
	b.WriteString("\tenv.AssertNoLeaks()\n")
	b.WriteString("}\n")

	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return "", fmt.Errorf("format generated replay test: %w", err)
	}
	return string(formatted), nil
}

func renderReplaySelector(selector, target string) string {
	sel := selector
	if sel == "" {
		sel = target
	}
	switch {
	case strings.HasPrefix(sel, "role:"):
		parts := strings.SplitN(strings.TrimPrefix(sel, "role:"), ":", 2)
		role := parts[0]
		if role == "" {
			role = "button"
		}
		if len(parts) == 2 && parts[1] != "" {
			return fmt.Sprintf("dom.ByRole(%q, %q)", role, parts[1])
		}
		return fmt.Sprintf("dom.ByRole(%q)", role)
	case strings.HasPrefix(sel, "label:"):
		return fmt.Sprintf("dom.ByLabel(%q)", strings.TrimPrefix(sel, "label:"))
	case strings.HasPrefix(sel, "text:"):
		return fmt.Sprintf("dom.ByText(%q)", strings.TrimPrefix(sel, "text:"))
	case strings.HasPrefix(sel, "testid:"):
		return fmt.Sprintf("dom.ByTestID(%q)", strings.TrimPrefix(sel, "testid:"))
	case strings.HasPrefix(sel, "data-testid="):
		return fmt.Sprintf("dom.ByTestID(%q)", strings.Trim(strings.TrimPrefix(sel, "data-testid="), `"'`))
	default:
		if sel == "" {
			sel = "unknown"
		}
		return fmt.Sprintf("dom.ByTestID(%q)", sel)
	}
}

func parseReplayDurationMs(val string, fallback int64) int64 {
	if val != "" {
		if ms, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64); err == nil {
			return ms
		}
		if d, err := time.ParseDuration(strings.TrimSpace(val)); err == nil {
			return d.Milliseconds()
		}
	}
	return fallback
}

func parseReplayBool(val string, fallback bool) bool {
	if val == "" {
		return fallback
	}
	b, err := strconv.ParseBool(strings.TrimSpace(val))
	if err != nil {
		return fallback
	}
	return b
}

func sanitizeReplayComment(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}
