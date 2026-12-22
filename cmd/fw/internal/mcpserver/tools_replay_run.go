package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// AgentReplayDOMHub is the optional capability fw_replay_run needs from a
// managed browser: the serialized document, which is what replay hashes.
type AgentReplayDOMHub interface {
	DOMHTML(ctx context.Context, sessionID string) (string, error)
}

type replayRunHub interface {
	AgentDriveHub
	AgentReplayDOMHub
}

// replayRunStep is one replayed step in fw_replay_run output. Status is "ok",
// "diverged", "error" or "skipped" (the step has no browser or testkit form).
type replayRunStep struct {
	Seq           int           `json:"seq"`
	Kind          string        `json:"kind"`
	Selector      string        `json:"selector,omitempty"`
	Target        string        `json:"target,omitempty"`
	Status        string        `json:"status"`
	DurationMs    int64         `json:"durationMs"`
	DOMHash       string        `json:"domHash,omitempty"`
	Expected      string        `json:"expectedDOMHash,omitempty"`
	ConsoleErrors []string      `json:"consoleErrors,omitempty"`
	Causal        []CausalEvent `json:"causal,omitempty"`
	Error         string        `json:"error,omitempty"`
	Note          string        `json:"note,omitempty"`
}

// replayRunSignal is a signal write made by the diverging step.
type replayRunSignal struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// replayRunDivergence is the first step whose DOM differs from its expected hash.
type replayRunDivergence struct {
	Seq         int               `json:"seq"`
	Kind        string            `json:"kind"`
	Selector    string            `json:"selector,omitempty"`
	Expected    string            `json:"expected"`
	Got         string            `json:"got"`
	Diff        replayRunDiff     `json:"diff"`
	Signals     []replayRunSignal `json:"signals,omitempty"`
	Why         string            `json:"why"`
	Explanation *WhyExplanation   `json:"explanation,omitempty"`
}

// replayRunOutput is the result of fw_replay_run and of `fw replay run --json`.
type replayRunOutput struct {
	Target       string               `json:"target"`
	SessionID    string               `json:"sessionId,omitempty"`
	OK           bool                 `json:"ok"`
	StepCount    int                  `json:"stepCount"`
	Steps        []replayRunStep      `json:"steps"`
	FinalDOMHash string               `json:"finalDOMHash,omitempty"`
	Divergence   *replayRunDivergence `json:"divergence,omitempty"`
	// Session is the session with per-step hashes from this run, set by stampHashes.
	Session *replaySession `json:"session,omitempty"`
	Error   string         `json:"error,omitempty"`
}

// replayRunTestkitOutput is what the generated testkit runner writes to FW_REPLAY_OUT.
type replayRunTestkitOutput struct {
	Report  replayRunTestkitReport `json:"report"`
	Session *replaySession         `json:"session,omitempty"`
}

type replayRunTestkitReport struct {
	OK           bool                   `json:"ok"`
	Steps        []replayRunTestkitStep `json:"steps"`
	FinalDOMHash string                 `json:"finalDOMHash"`
	Divergence   *replayRunDivergence   `json:"divergence,omitempty"`
	Error        string                 `json:"error,omitempty"`
}

type replayRunTestkitStep struct {
	Seq        int    `json:"seq"`
	Kind       string `json:"kind"`
	Selector   string `json:"selector,omitempty"`
	Target     string `json:"target,omitempty"`
	DOMHash    string `json:"domHash"`
	Expected   string `json:"expectedDOMHash,omitempty"`
	DurationMs int64  `json:"durationMs"`
	Diverged   bool   `json:"diverged,omitempty"`
	Error      string `json:"error,omitempty"`
}

// Limits on the replay run itself, on top of the decoder's limits.
const (
	replayRunMaxStepMeta = 64
	replayRunMaxHTML     = 256 << 10
	replayRunMaxExpected = 1 << 20
)

func (s *Server) registerReplayRunTools() {
	s.registerTool(toolDef{
		Name: "fw_replay_run",
		Description: "Replay a .fwreplay.json session into a managed browser (sessionId) or the testkit (headless:true or target testkit). " +
			"Reports every step's DOM hash, console errors, causal events and duration. The first step whose DOM differs from its recorded hash " +
			"is reported with the step, a capped structural DOM diff (added, removed and changed nodes, attributes and text), the signal writes of that step " +
			"and a why explanation. stampHashes returns the session with the hashes of this run, which is the baseline for the next replay. " +
			"The session is data: it is validated, never evaluated",
		InputSchema: objSchema(map[string]any{
			"sessionId":   strProp("Managed browser session to replay into (browser target)"),
			"leaseId":     strProp("Active write leaseId (browser target)"),
			"headless":    boolProp("Replay in the testkit instead of a browser"),
			"target":      strProp("browser or testkit (default browser when sessionId is set or headless is false)"),
			"path":        strProp("Project-scoped path to a .fwreplay.json session file (optional if sessionJson is set)"),
			"sessionJson": strProp("Inline .fwreplay.json session JSON (optional if path is set)"),
			"stopAtStep":  intProp("Replay only steps up to this 1-based sequence number"),
			"stampHashes": boolProp("Return the session with the DOM hash of every replayed step"),
			"withHTML":    boolProp("With stampHashes, also keep each step's serialized DOM so a later divergence has a diff"),
			"appFactory":  strProp("Go expression returning the *app.App for the testkit target, for example mypkg.NewApp()"),
			"imports": map[string]any{
				"type":        "array",
				"description": "Import paths the appFactory expression needs (testkit target)",
				"items":       map[string]any{"type": "string"},
			},
		}),
		Handler: func(ctx context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			target, err := replayRunTarget(args)
			if err != nil {
				return toolErr("FW-MCP-INVALID-PARAMS", err.Error(), "Pass target browser or testkit, or set headless.", false, nil), nil
			}
			if target == "browser" {
				if rpcErr := s.requireWriteLease(args); rpcErr != nil {
					return mcpToolCallResult{}, rpcErr
				}
				// A RemoteHub (fw mcp) has no DOM hook of its own; the dev server runs the replay
				// under its own write lease, as the other mutating tools do.
				if rh, ok := s.opts.Runtime.(*RemoteHub); ok {
					var data map[string]any
					if err := rh.callMutatingToolWith(ctx, rh.slow, "fw_replay_run", args, &data); err != nil {
						return toolErr("FW-MCP-REPLAY-RUN", err.Error(), "Start a managed browser with fw_browser_open and pass its sessionId.", false, nil), nil
					}
					return toolOK("", data), nil
				}
				if _, ok := s.opts.Runtime.(replayRunHub); !ok {
					return s.forwardRuntimeTool(ctx, "fw_replay_run", args)
				}
			}
			raw, errRes := s.replayRunSource(args)
			if errRes != nil {
				return *errRes, nil
			}
			sess, err := decodeReplaySession(raw)
			if err != nil {
				return toolErr("FW-MCP-REPLAY-DECODE", err.Error(), "Ensure the file contains a valid .fwreplay.json session.", false, nil), nil
			}
			if err := validateReplayRunSession(sess); err != nil {
				return toolErr("FW-MCP-REPLAY-INVALID", err.Error(), "Expected hashes must be fnv1a64:<16 hex digits> and HTML must stay under 256 KiB per step.", false, nil), nil
			}
			if stop := intArg(args, "stopAtStep", 0); stop > 0 && stop < len(sess.Steps) {
				sess.Steps = sess.Steps[:stop]
			}
			stamp, _ := args["stampHashes"].(bool)
			withHTML, _ := args["withHTML"].(bool)
			if target == "testkit" {
				return s.replayRunTestkit(ctx, sess, args, stamp, withHTML)
			}
			return s.replayRunBrowser(ctx, sess, args, stamp, withHTML)
		},
	})
}

func replayRunTarget(args map[string]any) (string, error) {
	target, _ := args["target"].(string)
	headless, _ := args["headless"].(bool)
	sessionID, _ := args["sessionId"].(string)
	switch target {
	case "":
		if headless || strings.TrimSpace(sessionID) == "" {
			return "testkit", nil
		}
		return "browser", nil
	case "browser", "testkit":
		if target == "browser" && headless {
			return "", fmt.Errorf("target browser conflicts with headless:true")
		}
		return target, nil
	default:
		return "", fmt.Errorf("unknown target %q", target)
	}
}

func (s *Server) replayRunSource(args map[string]any) ([]byte, *mcpToolCallResult) {
	rawPath, _ := args["path"].(string)
	inline, _ := args["sessionJson"].(string)
	switch {
	case strings.TrimSpace(rawPath) != "":
		return s.readProjectReplayFile(rawPath)
	case strings.TrimSpace(inline) != "":
		return []byte(inline), nil
	default:
		res := toolErr("FW-MCP-REPLAY-INVALID", "either path or sessionJson is required", "Pass a project-scoped .fwreplay.json path or inline sessionJson.", false, nil)
		return nil, &res
	}
}

// validateReplayRunSession checks the expectations of a session a person or a
// tool supplied. Nothing in it is evaluated; only sizes and shapes are checked.
func validateReplayRunSession(sess replaySession) error {
	for i, st := range sess.Steps {
		if len(st.Meta) > replayRunMaxStepMeta {
			return fmt.Errorf("step %d has too many meta entries", i+1)
		}
		if h, ok := st.Meta["domHash"]; ok && !validReplayHash(h) {
			return fmt.Errorf("step %d: domHash must be fnv1a64:<16 hex digits>", i+1)
		}
		if html, ok := st.Meta["domHTML"]; ok && len(html) > replayRunMaxHTML {
			return fmt.Errorf("step %d: domHTML exceeds %d bytes", i+1, replayRunMaxHTML)
		}
	}
	if sess.ExpectedDOMHash != "" && !validReplayHash(sess.ExpectedDOMHash) {
		return fmt.Errorf("expectedDOMHash must be fnv1a64:<16 hex digits>")
	}
	return nil
}

func validReplayHash(h string) bool {
	const prefix = "fnv1a64:"
	if len(h) != len(prefix)+16 || !strings.HasPrefix(h, prefix) {
		return false
	}
	for _, c := range h[len(prefix):] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// replayRunHashDOM matches replay.HashDOM: FNV-1a 64 over the serialized DOM.
func replayRunHashDOM(html string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(html))
	return fmt.Sprintf("fnv1a64:%016x", h.Sum64())
}

// replayStepDriveActions maps one replay step to fw_drive actions. Kinds that
// need the Go side (timers, connectivity, RPC and signal fakes) have no browser
// form and come back with a reason, so they are reported and not guessed at.
func replayStepDriveActions(st replayStep) ([]DriveAction, string) {
	sel := replayRunCSS(firstNonEmptyString(st.Selector, st.Target))
	switch st.Kind {
	case "click":
		if sel == "" {
			return nil, "click step has no selector"
		}
		return []DriveAction{{Type: "click", Selector: sel}}, ""
	case "input":
		if sel == "" {
			return nil, "input step has no selector"
		}
		return []DriveAction{{Type: "type", Selector: sel, Text: st.Value}}, ""
	case "submit":
		if sel == "" {
			sel = "form"
		}
		return []DriveAction{{Type: "click", Selector: sel + " [type=submit]"}}, ""
	case "navigate":
		target := firstNonEmptyString(st.Target, st.Value)
		if target == "" {
			target = "/"
		}
		return []DriveAction{{Type: "navigate", URL: target}}, ""
	default:
		return nil, "the " + st.Kind + " step is not replayed in a browser; its DOM is not checked"
	}
}

// replayRunCSS converts the testkit selector forms that have a CSS equivalent.
// role: selectors have none and are rejected by the browser, which reports them.
func replayRunCSS(sel string) string {
	if id, ok := strings.CutPrefix(sel, "testid:"); ok {
		return `[data-testid="` + strings.ReplaceAll(id, `"`, `\"`) + `"]`
	}
	return sel
}

func firstNonEmptyString(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Server) replayRunBrowser(ctx context.Context, sess replaySession, args map[string]any, stamp, withHTML bool) (mcpToolCallResult, *rpcError) {
	hub, ok := s.opts.Runtime.(replayRunHub)
	if !ok {
		return toolErr("FW-MCP-UNSUPPORTED", "runtime hub does not support fw_replay_run in a browser", "", false, nil), nil
	}
	sid, _ := args["sessionId"].(string)
	out := replayRunOutput{Target: "browser", SessionID: sid, OK: true, StepCount: len(sess.Steps), Steps: make([]replayRunStep, 0, len(sess.Steps))}
	stamped := sess
	stamped.Steps = make([]replayStep, len(sess.Steps))
	lastHash := ""
	if err := replayRunAwaitBoot(ctx, hub, sid); err != nil {
		out.OK = false
		out.Error = err.Error()
		return toolOK("", out), nil
	}
	for i, st := range sess.Steps {
		seq := st.Seq
		if seq == 0 {
			seq = i + 1
		}
		row := replayRunStep{Seq: seq, Kind: st.Kind, Selector: st.Selector, Target: st.Target}
		stamped.Steps[i] = st
		actions, reason := replayStepDriveActions(st)
		if reason != "" {
			row.Status, row.Note = "skipped", reason
			out.Steps = append(out.Steps, row)
			continue
		}
		started := time.Now()
		dr, err := hub.Drive(ctx, sid, actions)
		if err != nil {
			row.Status, row.Error = "error", err.Error()
			row.DurationMs = time.Since(started).Milliseconds()
			out.Steps = append(out.Steps, row)
			out.OK = false
			continue
		}
		if st.Kind == "navigate" {
			// The page reloads under the same session; wait for it to boot again
			// before its DOM is read.
			if err := replayRunAwaitBoot(ctx, hub, sid); err != nil {
				row.Status, row.Error = "error", err.Error()
				row.DurationMs = time.Since(started).Milliseconds()
				out.Steps = append(out.Steps, row)
				out.OK = false
				continue
			}
		}
		for _, ds := range dr.Steps {
			row.ConsoleErrors = append(row.ConsoleErrors, ds.ConsoleErrors...)
			row.Causal = append(row.Causal, ds.Causal...)
			if !ds.Passed && ds.Error != "" && row.Error == "" {
				row.Error = ds.Error
			}
		}
		html, err := hub.DOMHTML(ctx, sid)
		if err != nil {
			row.Status, row.Error = "error", err.Error()
			row.DurationMs = time.Since(started).Milliseconds()
			out.Steps = append(out.Steps, row)
			out.OK = false
			continue
		}
		row.DOMHash = replayRunHashDOM(html)
		row.DurationMs = time.Since(started).Milliseconds()
		row.Status = "ok"
		if row.Error != "" {
			row.Status = "error"
			out.OK = false
		}
		lastHash = row.DOMHash
		if stamp {
			stamped.Steps[i] = replayRunStamp(st, row.DOMHash, html, withHTML)
		}
		if expected := st.Meta["domHash"]; expected != "" {
			row.Expected = expected
			if expected != row.DOMHash {
				row.Status = "diverged"
				out.OK = false
				if out.Divergence == nil {
					out.Divergence = s.replayRunBrowserDivergence(ctx, hub, sid, row, st, html)
				}
			}
		}
		out.Steps = append(out.Steps, row)
	}
	out.FinalDOMHash = lastHash
	if stamp {
		out.Session = &stamped
	}
	return toolOK("", out), nil
}

// replayRunStamp copies st with the hash of the run, and the HTML when asked.
func replayRunStamp(st replayStep, hash, html string, withHTML bool) replayStep {
	cp := st
	cp.Meta = make(map[string]string, len(st.Meta)+2)
	for k, v := range st.Meta {
		cp.Meta[k] = v
	}
	cp.Meta["domHash"] = hash
	if withHTML && len(html) <= replayRunMaxHTML {
		cp.Meta["domHTML"] = html
	}
	return cp
}

// replayRunBrowserDivergence builds the report for the first divergent step of a
// browser run: a capped diff against the recorded HTML, the causal events of the
// step, and a fw_why explanation of the first node that differs.
func (s *Server) replayRunBrowserDivergence(ctx context.Context, hub replayRunHub, sid string, row replayRunStep, st replayStep, got string) *replayRunDivergence {
	dv := &replayRunDivergence{
		Seq: row.Seq, Kind: row.Kind, Selector: firstNonEmptyString(row.Selector, row.Target),
		Expected: row.Expected, Got: row.DOMHash,
	}
	for _, ce := range row.Causal {
		if ce.Kind == "signal" {
			dv.Signals = append(dv.Signals, replayRunSignal{Name: ce.Target, Value: ce.Detail})
		}
	}
	if want, ok := st.Meta["domHTML"]; ok {
		dv.Diff = replayRunDiffHTML(want, got, rrMaxChanges)
	} else {
		dv.Diff = replayRunDiff{Error: "the baseline has no domHTML; stamp the session with withHTML to get a diff"}
	}
	dv.Why = replayRunWhy(dv)
	if wh, ok := s.opts.Runtime.(AgentWhyHub); ok && len(dv.Diff.Changes) > 0 {
		for _, c := range dv.Diff.Changes {
			if c.Op == "removed" {
				continue
			}
			if exp, err := wh.Why(ctx, sid, c.Path); err == nil {
				dv.Explanation = &exp
				dv.Why += "; fw_why " + c.Path + ": " + exp.Explanation
			}
			break
		}
	}
	return dv
}

// replayRunWhy is the one-line explanation shared by both targets.
func replayRunWhy(dv *replayRunDivergence) string {
	var b strings.Builder
	fmt.Fprintf(&b, "step %d (%s", dv.Seq, dv.Kind)
	if dv.Selector != "" {
		b.WriteString(" " + dv.Selector)
	}
	b.WriteString(") produced DOM hash " + dv.Got + ", expected " + dv.Expected)
	if dv.Diff.Error != "" {
		b.WriteString("; " + dv.Diff.Error)
		return b.String()
	}
	fmt.Fprintf(&b, "; %d added, %d removed, %d changed", dv.Diff.Added, dv.Diff.Removed, dv.Diff.Changed)
	if len(dv.Diff.Changes) > 0 {
		b.WriteString("; first difference " + dv.Diff.Changes[0].Op + " at " + dv.Diff.Changes[0].Path)
	}
	return b.String()
}

// replayRunTestkit runs the session through replay.Run in a generated test inside
// the project, so the testkit replays the same app the project builds.
func (s *Server) replayRunTestkit(ctx context.Context, sess replaySession, args map[string]any, stamp, withHTML bool) (mcpToolCallResult, *rpcError) {
	appFactory, _ := args["appFactory"].(string)
	if strings.TrimSpace(appFactory) == "" {
		return toolErr("FW-MCP-INVALID-PARAMS", "the testkit target needs appFactory", "Pass a Go expression that returns the *app.App, for example mypkg.NewApp().", false, nil), nil
	}
	imports := stringSliceArg(args, "imports")
	raw, err := json.Marshal(sess)
	if err != nil {
		return toolErr("FW-MCP-REPLAY-FORMAT", err.Error(), "", false, nil), nil
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return toolErr("FW-MCP-REPLAY-RUN", err.Error(), "", false, nil), nil
	}
	runName := "run-" + hex.EncodeToString(id[:])
	code, err := renderReplayRunTest(raw, appFactory, imports, stamp, withHTML)
	if err != nil {
		return toolErr("FW-MCP-REPLAY-FORMAT", err.Error(), "Check appFactory and imports.", false, nil), nil
	}
	root := filepath.Join(s.opts.ProjectDir, ".fw", "replay-run")
	dir := filepath.Join(root, runName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return toolErr("FW-MCP-REPLAY-RUN", err.Error(), "", false, nil), nil
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.WriteFile(filepath.Join(dir, "replay_run_test.go"), []byte(code), 0o600); err != nil {
		return toolErr("FW-MCP-REPLAY-RUN", err.Error(), "", false, nil), nil
	}
	resultPath := filepath.Join(dir, "result.json")
	cmd := exec.CommandContext(ctx, "go", "test", "-count=1", "-run", "^TestFWReplayRun$", "./.fw/replay-run/"+runName)
	cmd.Dir = s.opts.ProjectDir
	cmd.Env = append(os.Environ(), "FW_REPLAY_OUT="+resultPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return toolErr("FW-MCP-REPLAY-RUN", "testkit replay did not run: "+tailText(string(out), 2000), "Fix the appFactory or imports so the generated test compiles.", false, nil), nil
	}
	data, err := os.ReadFile(resultPath)
	if err != nil {
		return toolErr("FW-MCP-REPLAY-RUN", "testkit replay wrote no result: "+err.Error(), "", false, nil), nil
	}
	var tk replayRunTestkitOutput
	if err := json.Unmarshal(data, &tk); err != nil {
		return toolErr("FW-MCP-REPLAY-RUN", "decode testkit result: "+err.Error(), "", false, nil), nil
	}
	res := replayRunOutput{
		Target: "testkit", OK: tk.Report.OK, StepCount: len(sess.Steps),
		Steps: make([]replayRunStep, 0, len(tk.Report.Steps)), FinalDOMHash: tk.Report.FinalDOMHash,
		Divergence: tk.Report.Divergence, Error: tk.Report.Error, Session: tk.Session,
	}
	for _, st := range tk.Report.Steps {
		row := replayRunStep{Seq: st.Seq, Kind: st.Kind, Selector: st.Selector, Target: st.Target,
			Status: "ok", DurationMs: st.DurationMs, DOMHash: st.DOMHash, Expected: st.Expected, Error: st.Error}
		switch {
		case st.Diverged:
			row.Status = "diverged"
		case st.Error != "":
			row.Status = "error"
		}
		res.Steps = append(res.Steps, row)
	}
	return toolOK("", res), nil
}

// renderReplayRunTest renders the _test.go file that replays the session and
// writes a replayRunTestkitOutput JSON document to $FW_REPLAY_OUT. The session
// travels as a quoted string and is decoded by replay.DecodeJSON, never as code.
func renderReplayRunTest(sessionJSON []byte, appFactory string, imports []string, stamp, withHTML bool) (string, error) {
	for _, imp := range imports {
		if strings.ContainsAny(imp, "\"`\n\r") {
			return "", fmt.Errorf("invalid import path %q", imp)
		}
	}
	if strings.ContainsAny(appFactory, "\n\r") {
		return "", fmt.Errorf("appFactory must be a single Go expression")
	}
	var b strings.Builder
	b.WriteString("// Code generated by fw_replay_run. DO NOT EDIT.\n\n")
	b.WriteString("package replayrun\n\n")
	b.WriteString("import (\n\t\"encoding/json\"\n\t\"os\"\n\t\"testing\"\n\n")
	b.WriteString("\t\"github.com/monstercameron/GoWebFrameWerks/replay\"\n")
	for _, imp := range imports {
		b.WriteString("\t" + strconv.Quote(imp) + "\n")
	}
	b.WriteString(")\n\n")
	b.WriteString("const replaySessionJSON = " + strconv.Quote(string(sessionJSON)) + "\n\n")
	b.WriteString("type replayRunOutput struct {\n\tReport  replay.Report   `json:\"report\"`\n\tSession *replay.Session `json:\"session,omitempty\"`\n}\n\n")
	b.WriteString("func TestFWReplayRun(t *testing.T) {\n")
	b.WriteString("\tsess, err := replay.DecodeJSON([]byte(replaySessionJSON))\n")
	b.WriteString("\tif err != nil {\n\t\tt.Fatalf(\"decode session: %v\", err)\n\t}\n")
	b.WriteString("\tres := replay.Run(t, " + appFactory + ", sess)\n")
	b.WriteString("\tout := replayRunOutput{Report: replay.ReportOf(res)}\n")
	if stamp {
		b.WriteString("\tstamped, err := replay.Stamp(sess, res, " + strconv.FormatBool(withHTML) + ")\n")
		b.WriteString("\tif err != nil {\n\t\tt.Fatalf(\"stamp: %v\", err)\n\t}\n")
		b.WriteString("\tout.Session = &stamped\n")
	}
	b.WriteString("\tdata, err := json.Marshal(out)\n")
	b.WriteString("\tif err != nil {\n\t\tt.Fatalf(\"encode result: %v\", err)\n\t}\n")
	b.WriteString("\tif err := os.WriteFile(os.Getenv(\"FW_REPLAY_OUT\"), data, 0o600); err != nil {\n\t\tt.Fatalf(\"write result: %v\", err)\n\t}\n")
	b.WriteString("}\n")
	return b.String(), nil
}

func tailText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// replayRunAwaitBoot waits until the page's loader has finished booting, so the
// first step runs against the mounted app and not the loading shell. A page
// with no boot marker is ready at once.
func replayRunAwaitBoot(ctx context.Context, hub replayRunHub, sid string) error {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	deadline := time.Now().Add(replayBootTimeout)
	for {
		html, err := hub.DOMHTML(ctx, sid)
		if err != nil {
			return err
		}
		if !strings.Contains(html, `data-fw-boot="loading"`) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the page did not finish booting within %s", replayBootTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// replayBootTimeout bounds the wait for a page to finish booting before a replay.
const replayBootTimeout = 15 * time.Second
