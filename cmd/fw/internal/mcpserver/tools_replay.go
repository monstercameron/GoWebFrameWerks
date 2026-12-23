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
	s.registerReplayRunTools()
	s.registerTestFailuresTool()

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
		Description: "Generate a formatted Go testkit regression test from a .fwreplay.json file or inline sessionJson (read-only preview). To reproduce a late response, mark one rpc_response with meta.deferred=true and a valid Go identifier in meta.call; the generated test registers a DeferredQuery before hydration and resolves it at that recorded step.",
		InputSchema: objSchema(map[string]any{
			"path":        strProp("Project-scoped path to a .fwreplay.json session file (optional if sessionJson is set)"),
			"sessionJson": strProp("Inline .fwreplay.json session JSON payload (optional if path is set)"),
			"packageName": strProp("Go package name for the generated regression test (default app_test)"),
			"testName":    strProp("Go test function name (default TestReplayRegression)"),
			"appFactory":  strProp("Optional Go expression that returns the fixture *app.App for testkit.WithApp"),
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

			appFactory := appFactoryArg(args)
			code, err := renderReplayRegressionTest(packageName, testName, sess, appFactory)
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

func renderReplayRegressionTest(packageName, testName string, sess replaySession, appFactory ...string) (string, error) {
	return renderReplayRegressionTestWithImports(packageName, testName, sess, nil, appFactory...)
}

// renderReplayRegressionTestWithImports is renderReplayRegressionTest plus extra
// import paths for the appFactory expression.
func renderReplayRegressionTestWithImports(packageName, testName string, sess replaySession, extraImports []string, appFactory ...string) (string, error) {
	pkg := sanitizePackageName(packageName)
	fnName := sanitizeTestName(testName, "ReplayRegression")

	initialURL := sess.InitialURL
	if initialURL == "" {
		initialURL = "/"
	}

	g := newTestGen(appFactory)
	g.extraImports = extraImports
	var opts []string
	if sess.InitialLocale != "" {
		opts = append(opts, fmt.Sprintf("testkit.WithLocale(%q)", sess.InitialLocale))
	}
	plans := make(map[int]mockPlan)
	hoisted := make(map[string]bool)
	for _, st := range sess.Steps {
		if st.Kind != "rpc_response" {
			continue
		}
		p := g.planRPCMock(st)
		plans[st.Seq] = p
		// The first mock per procedure is registered before hydration so
		// mount-time calls see it; later ones replace it in step order.
		if p.reason == "" && !hoisted[p.proc] {
			hoisted[p.proc] = true
			g.mocks = append(g.mocks, p.line)
			p.line = ""
			plans[st.Seq] = p
		}
	}
	g.newEnv(initialURL, opts...)

	for _, st := range sess.Steps {
		switch st.Kind {
		case "click":
			g.line("%s.Click()", renderReplaySelector(st.Selector, st.Target))
			g.flush()
		case "input":
			g.line("%s.Input(%q)", renderReplaySelector(st.Selector, st.Target), st.Value)
			g.flush()
		case "submit":
			sel := st.Selector
			if sel == "" {
				sel = st.Target
			}
			if sel == "" {
				g.line("dom.ByRole(\"form\").Submit()")
			} else {
				g.line("%s.Submit()", renderReplaySelector(st.Selector, st.Target))
			}
			g.flush()
		case "navigate":
			target := st.Target
			if target == "" {
				target = st.Value
			}
			if target == "" {
				target = "/"
			}
			g.line("dom = env.HydrateSSR(%q)", target)
			g.flush()
		case "timer_advance":
			g.needsTime = true
			g.line("env.Clock().Advance(%d * time.Millisecond)", parseReplayDurationMs(st.Value, st.OffsetMs))
			g.flush()
		case "online":
			g.line("env.SetOnline(%t)", parseReplayBool(st.Value, true))
		case "reduced_motion":
			g.line("env.SetReducedMotion(%t)", parseReplayBool(st.Value, false))
		case "signal_set":
			g.flush()
			if !g.observeSignal(st.Target, st.Value) {
				g.unsupport("step %d signal_set %s = %s: testkit cannot force internal signal values; name a bound element as testid:<id> to observe it", st.Seq, st.Target, st.Value)
			}
		case "rpc_response":
			p := plans[st.Seq]
			switch {
			case p.reason != "":
				g.unsupport("%s", p.reason)
			case p.call != "":
				g.line("resolveQueryJSON(t, %s, %q)", p.call, st.Value)
				g.flush()
			case p.line != "":
				g.line("%s", p.line)
			}
		default:
			g.unsupport("step %d kind %q is not a known replay step", st.Seq, st.Kind)
		}
	}

	g.expectError(sess.ExpectedError)
	if sess.ExpectedDOMHash != "" {
		g.expectDOMHash(sess.ExpectedDOMHash)
	}
	g.body.WriteString("\n")
	g.flush()
	g.line("env.AssertNoLeaks()")

	doc := fmt.Sprintf("// %s reproduces a recorded replay session (format v%d).\n", fnName, sess.FormatVersion)
	formatted, err := format.Source([]byte(g.file(pkg, doc, fnName)))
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
