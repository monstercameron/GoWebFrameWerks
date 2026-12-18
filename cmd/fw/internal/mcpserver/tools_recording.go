package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"go/format"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
)

var serverRecordings sync.Map

type recordingStep struct {
	Kind      string `json:"kind"`
	Selector  string `json:"selector,omitempty"`
	By        string `json:"by,omitempty"`
	Role      string `json:"role,omitempty"`
	Name      string `json:"name,omitempty"`
	Target    string `json:"target,omitempty"`
	Value     any    `json:"value,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
}

type recordingSession struct {
	ID           string
	SessionID    string
	Label        string
	InitialURL   string
	StartedAt    string
	StoppedAt    string
	Stopped      bool
	Steps        []recordingStep
	Signals      []SignalSnapshot
	CausalEvents []CausalEvent
}

type recordingStore struct {
	mu              sync.Mutex
	byID            map[string]*recordingSession
	activeBySession map[string]string
}

func newRecordingStore() *recordingStore {
	return &recordingStore{
		byID:            make(map[string]*recordingSession),
		activeBySession: make(map[string]string),
	}
}

func (s *Server) recordings() *recordingStore {
	if v, ok := serverRecordings.Load(s); ok {
		return v.(*recordingStore)
	}
	st := newRecordingStore()
	actual, _ := serverRecordings.LoadOrStore(s, st)
	return actual.(*recordingStore)
}

func (st *recordingStore) start(sessionID, label, initialURL string) (*recordingSession, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	if initialURL == "" {
		initialURL = "/"
	}
	rec := &recordingSession{
		ID:         "rec-" + hex.EncodeToString(raw[:]),
		SessionID:  sessionID,
		Label:      label,
		InitialURL: initialURL,
		StartedAt:  time.Now().UTC().Format(time.RFC3339),
		Steps:      make([]recordingStep, 0, 8),
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	st.byID[rec.ID] = rec
	st.activeBySession[sessionID] = rec.ID
	return rec, nil
}

func (st *recordingStore) record(sessionID string, step recordingStep) bool {
	if step.Timestamp == "" {
		step.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	recID, ok := st.activeBySession[sessionID]
	if !ok && sessionID != "" {
		recID, ok = st.activeBySession[""]
	}
	if !ok && len(st.activeBySession) == 1 {
		for _, id := range st.activeBySession {
			recID = id
			ok = true
			break
		}
	}
	if !ok {
		return false
	}
	rec, exists := st.byID[recID]
	if !exists || rec.Stopped {
		return false
	}
	rec.Steps = append(rec.Steps, step)
	return true
}

func (st *recordingStore) stop(recordingID string, signals []SignalSnapshot, causal []CausalEvent) (recordingSession, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()

	rec, ok := st.byID[recordingID]
	if !ok {
		return recordingSession{}, false
	}
	if !rec.Stopped {
		rec.Stopped = true
		rec.StoppedAt = time.Now().UTC().Format(time.RFC3339)
		if st.activeBySession[rec.SessionID] == rec.ID {
			delete(st.activeBySession, rec.SessionID)
		}
		if len(signals) > 0 {
			rec.Signals = append([]SignalSnapshot(nil), signals...)
		}
		if len(causal) > 0 {
			rec.CausalEvents = append([]CausalEvent(nil), causal...)
			for _, ev := range causal {
				if step, ok := causalEventToStep(ev); ok {
					rec.Steps = append(rec.Steps, step)
				}
			}
		}
	}

	cp := *rec
	cp.Steps = append([]recordingStep(nil), rec.Steps...)
	cp.Signals = append([]SignalSnapshot(nil), rec.Signals...)
	cp.CausalEvents = append([]CausalEvent(nil), rec.CausalEvents...)
	return cp, true
}

func (st *recordingStore) get(recordingID string) (recordingSession, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()

	rec, ok := st.byID[recordingID]
	if !ok {
		return recordingSession{}, false
	}
	cp := *rec
	cp.Steps = append([]recordingStep(nil), rec.Steps...)
	cp.Signals = append([]SignalSnapshot(nil), rec.Signals...)
	cp.CausalEvents = append([]CausalEvent(nil), rec.CausalEvents...)
	return cp, true
}

func causalEventToStep(ev CausalEvent) (recordingStep, bool) {
	switch ev.Kind {
	case "click", "input", "navigate", "signal_set":
		step := recordingStep{
			Kind:   ev.Kind,
			Target: ev.Target,
		}
		if ev.Kind == "click" || ev.Kind == "input" {
			step.Selector = ev.Target
		}
		if ev.Detail != "" {
			step.Value = ev.Detail
		}
		return step, true
	default:
		return recordingStep{}, false
	}
}

func (s *Server) registerRecordingTools() {
	s.registerTool(toolDef{
		Name:        "fw_recording_start",
		Description: "Start recording user and runtime actions for a browser session",
		InputSchema: objSchema(map[string]any{
			"sessionId": strProp("Browser session ID (optional if 1 active)"),
			"label":     strProp("Optional label for this recording"),
		}),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			sid, _ := args["sessionId"].(string)
			label, _ := args["label"].(string)
			initialURL := "/"

			if s.opts.Runtime != nil {
				sessions := s.opts.Runtime.Sessions()
				if sid == "" && len(sessions) == 1 {
					sid = sessions[0].ID
				}
				for _, sess := range sessions {
					if sess.ID == sid && sess.URL != "" {
						initialURL = sess.URL
						break
					}
				}
			}

			rec, err := s.recordings().start(sid, label, initialURL)
			if err != nil {
				return toolErr("FW-MCP-RECORDING", err.Error(), "", false, nil), nil
			}
			return toolOK("", map[string]any{
				"recordingId": rec.ID,
				"sessionId":   rec.SessionID,
				"startedAt":   rec.StartedAt,
			}), nil
		},
	})

	s.registerTool(toolDef{
		Name:        "fw_recording_stop",
		Description: "Stop an active recording and snapshot captured steps and live runtime state",
		InputSchema: objSchema(map[string]any{
			"recordingId": strProp("Recording ID returned by fw_recording_start"),
		}, "recordingId"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			recID, _ := args["recordingId"].(string)
			if recID == "" {
				return toolErr("FW-MCP-RECORDING-INVALID", "recordingId is required", "", false, nil), nil
			}

			existing, ok := s.recordings().get(recID)
			if !ok {
				return toolErr("FW-MCP-RECORDING-NOT-FOUND", fmt.Sprintf("recording %q not found", recID), "Call fw_recording_start first.", false, nil), nil
			}

			var signals []SignalSnapshot
			var causal []CausalEvent
			if s.opts.Runtime != nil {
				if sigs, err := s.opts.Runtime.Signals(existing.SessionID); err == nil {
					signals = sigs
				}
				if events, err := s.opts.Runtime.CausalTrace(existing.SessionID); err == nil {
					causal = events
				}
			}

			snap, _ := s.recordings().stop(recID, signals, causal)
			out := map[string]any{
				"recordingId": snap.ID,
				"stepCount":   len(snap.Steps),
				"steps":       snap.Steps,
			}
			if len(snap.Signals) > 0 {
				out["signals"] = snap.Signals
			}
			if len(snap.CausalEvents) > 0 {
				out["causalEvents"] = snap.CausalEvents
			}
			return toolOK("", out), nil
		},
	})

	s.registerTool(toolDef{
		Name:           "fw_export_test",
		Description:    "Export a recorded session as a formatted Go testkit test file",
		Mutates:        true,
		SupportsDryRun: true,
		InputSchema: objSchema(map[string]any{
			"leaseId":     strProp("Active write leaseId (required when writing outPath with dryRun=false)"),
			"recordingId": strProp("Recording ID to export"),
			"testName":    strProp("Exported Go test function name (e.g. TestCheckoutFlow)"),
			"packageName": strProp("Go package name for generated test file (default app_test)"),
			"outPath":     strProp("Relative output file path inside project directory"),
			"dryRun":      boolProp("Return generated code and diff without writing to disk"),
		}, "recordingId"),
		Handler: func(_ context.Context, args map[string]any) (mcpToolCallResult, *rpcError) {
			recID, _ := args["recordingId"].(string)
			if recID == "" {
				return toolErr("FW-MCP-RECORDING-INVALID", "recordingId is required", "", false, nil), nil
			}
			rec, ok := s.recordings().get(recID)
			if !ok {
				return toolErr("FW-MCP-RECORDING-NOT-FOUND", fmt.Sprintf("recording %q not found", recID), "Call fw_recording_start first.", false, nil), nil
			}

			testName, _ := args["testName"].(string)
			packageName, _ := args["packageName"].(string)
			outPath, _ := args["outPath"].(string)
			dryRun, _ := args["dryRun"].(bool)

			code, err := renderTestkitFile(rec, testName, packageName)
			if err != nil {
				return toolErr("FW-MCP-EXPORT-FORMAT", err.Error(), "", false, nil), nil
			}

			relPath := "recorded_test.go"
			oldCode := ""
			if outPath != "" {
				cleanRel, err := validateRelativeOutPath(outPath)
				if err != nil {
					return toolErr("FW-MCP-EXPORT-PATH", err.Error(), "Use a relative path inside the project directory.", false, nil), nil
				}
				relPath = cleanRel
				if existing, err := s.readRootFile(relPath); err == nil {
					oldCode = string(existing)
				}
			}

			diff := unifiedDiff(relPath, oldCode, code)
			rev := sha256Revision([]byte(code))

			if dryRun || outPath == "" {
				return toolOK(rev, map[string]any{
					"code":    code,
					"diff":    diff,
					"dryRun":  true,
					"written": false,
				}), nil
			}

			if rpcErr := s.checkMutationLease(args); rpcErr != nil {
				return mcpToolCallResult{}, rpcErr
			}

			if err := s.writeRootFileAtomic(relPath, []byte(code)); err != nil {
				return toolErr("FW-MCP-EXPORT-WRITE", err.Error(), "", false, nil), nil
			}

			return toolOK(rev, map[string]any{
				"code":    code,
				"diff":    diff,
				"outPath": relPath,
				"dryRun":  false,
				"written": true,
			}), nil
		},
	})
}

func (s *Server) checkMutationLease(args map[string]any) *rpcError {
	leaseID, _ := args["leaseId"].(string)
	if leaseID == "" && s.stdioLease != "" {
		leaseID = s.stdioLease
	}
	if code, err := s.leases.Require(leaseID); err != nil {
		return &rpcError{Code: code, Message: err.Error()}
	}
	return nil
}

func validateRelativeOutPath(outPath string) (string, error) {
	if filepath.IsAbs(outPath) {
		return "", errors.New("outPath must be relative to project directory")
	}
	slash := filepath.ToSlash(filepath.Clean(outPath))
	if slash == "." || slash == "" || strings.HasPrefix(slash, "../") || slash == ".." || strings.HasPrefix(slash, "/") {
		return "", errors.New("outPath escapes project directory")
	}
	return slash, nil
}

func renderTestkitFile(rec recordingSession, testName, packageName string) (string, error) {
	pkg := sanitizePackageName(packageName)
	fnName := sanitizeTestName(testName, rec.Label)

	initialURL := rec.InitialURL
	if initialURL == "" {
		initialURL = "/"
	}

	steps := rec.Steps
	startIdx := 0
	if len(steps) > 0 && steps[0].Kind == "navigate" && steps[0].Target != "" {
		initialURL = steps[0].Target
		startIdx = 1
	}

	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	b.WriteString("import (\n")
	b.WriteString("\t\"testing\"\n\n")
	b.WriteString("\t\"github.com/monstercameron/GoWebFrameWerks/testkit\"\n")
	b.WriteString(")\n\n")

	if rec.Label != "" {
		fmt.Fprintf(&b, "// %s reproduces recorded session %q (%s).\n", fnName, rec.Label, sanitizeReplayComment(rec.ID))
	} else {
		fmt.Fprintf(&b, "// %s reproduces recorded session %s.\n", fnName, sanitizeReplayComment(rec.ID))
	}
	fmt.Fprintf(&b, "func %s(t *testing.T) {\n", fnName)
	fmt.Fprintf(&b, "\tenv := testkit.New(t, testkit.InitialURL(%q))\n", initialURL)
	fmt.Fprintf(&b, "\tdom := env.HydrateSSR(%q)\n\n", initialURL)

	for _, step := range steps[startIdx:] {
		switch step.Kind {
		case "navigate":
			target := step.Target
			if target == "" {
				target = "/"
			}
			fmt.Fprintf(&b, "\tdom = env.HydrateSSR(%q)\n", target)
			b.WriteString("\tenv.Flush()\n")
		case "click":
			fmt.Fprintf(&b, "\t%s.Click()\n", renderSelectorExpr(step))
			b.WriteString("\tenv.Flush()\n")
		case "input":
			val := fmt.Sprint(step.Value)
			if step.Value == nil {
				val = ""
			}
			fmt.Fprintf(&b, "\t%s.Input(%q)\n", renderSelectorExpr(step), val)
			b.WriteString("\tenv.Flush()\n")
		case "signal_set":
			key := step.Target
			if key == "" {
				key = step.Name
			}
			fmt.Fprintf(&b, "\t// Signal update: %s = %s\n", sanitizeReplayComment(key), sanitizeReplayComment(fmt.Sprint(step.Value)))
			b.WriteString("\tenv.Flush()\n")
		}
	}

	if len(rec.Signals) > 0 {
		b.WriteString("\n\t// Captured live signals:\n")
		for _, sig := range rec.Signals {
			fmt.Fprintf(&b, "\t// - %s = %s\n", sanitizeReplayComment(sig.Key), sanitizeReplayComment(fmt.Sprint(sig.Value)))
		}
	}

	b.WriteString("\n\tenv.Flush()\n")
	b.WriteString("\tenv.AssertNoLeaks()\n")
	b.WriteString("}\n")

	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return "", fmt.Errorf("format generated test: %w", err)
	}
	return string(formatted), nil
}

func renderSelectorExpr(step recordingStep) string {
	by, role, name := resolveStepSelector(step)
	switch by {
	case "role":
		if name != "" {
			return fmt.Sprintf("dom.ByRole(%q, %q)", role, name)
		}
		return fmt.Sprintf("dom.ByRole(%q)", role)
	case "label":
		return fmt.Sprintf("dom.ByLabel(%q)", name)
	default:
		return fmt.Sprintf("dom.ByTestID(%q)", name)
	}
}

func resolveStepSelector(step recordingStep) (by, role, name string) {
	if step.By != "" {
		by = strings.ToLower(step.By)
		role = step.Role
		name = step.Name
		if name == "" {
			name = step.Target
		}
		if name == "" {
			name = step.Selector
		}
		if by == "role" && role == "" {
			role = "button"
		}
		return by, role, name
	}

	sel := step.Selector
	if sel == "" {
		sel = step.Target
	}
	switch {
	case strings.HasPrefix(sel, "role:"):
		parts := strings.SplitN(strings.TrimPrefix(sel, "role:"), ":", 2)
		role = parts[0]
		if len(parts) == 2 {
			name = parts[1]
		}
		if role == "" {
			role = "button"
		}
		return "role", role, name
	case strings.HasPrefix(sel, "label:"):
		return "label", "", strings.TrimPrefix(sel, "label:")
	case strings.HasPrefix(sel, "testid:"):
		return "testid", "", strings.TrimPrefix(sel, "testid:")
	case strings.HasPrefix(sel, "data-testid="):
		v := strings.TrimPrefix(sel, "data-testid=")
		return "testid", "", strings.Trim(v, `"'`)
	default:
		if sel == "" {
			sel = "unknown"
		}
		return "testid", "", sel
	}
}

func sanitizePackageName(pkg string) string {
	var b strings.Builder
	for i, r := range pkg {
		if unicode.IsLetter(r) || r == '_' || (i > 0 && unicode.IsDigit(r)) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	if b.Len() == 0 {
		return "app_test"
	}
	return b.String()
}

func sanitizeTestName(name, label string) string {
	raw := name
	if raw == "" {
		raw = label
	}
	var parts []string
	var cur strings.Builder
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else if cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	if len(parts) == 0 {
		return "TestRecordedSession"
	}
	var out strings.Builder
	for _, p := range parts {
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		out.WriteString(string(runes))
	}
	res := out.String()
	if !strings.HasPrefix(res, "Test") {
		res = "Test" + res
	}
	if res == "Test" {
		return "TestRecordedSession"
	}
	return res
}
