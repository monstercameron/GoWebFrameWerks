package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

type mockDebugHub struct {
	baseOnlyRuntimeHub

	lastBreaks BreaksRequest
	lastConfig BreakConfigRequest
	lastProbes ProbesRequest
	configErr  error
	stackErr   error
}

var _ AgentDebugHub = (*mockDebugHub)(nil)

func (m *mockDebugHub) Breaks(_ context.Context, sessionID string, req BreaksRequest) (BreaksReport, error) {
	m.lastBreaks = req
	return BreaksReport{
		SessionID: sessionID,
		Route:     "/",
		Breaks: []BreakSnapshot{{
			Seq: 4, Label: "cart.add", Mode: "record", Hit: 4,
			Fields:     []BreakField{{Key: "qty", Kind: "int", Value: "2"}},
			Stack:      []BreakFrame{{Function: "main.add", File: "/src/main.go", Line: 10}},
			OwnerChain: []BreakOwnerRef{{ID: 2, Label: "child"}},
			Causal:     []CausalEvent{{Kind: "signal.set", Target: "cart.count", Detail: "1 -> 2"}},
		}},
	}, nil
}

func (m *mockDebugHub) ConfigureBreak(_ context.Context, sessionID string, req BreakConfigRequest) (BreakConfigResult, error) {
	m.lastConfig = req
	if m.configErr != nil {
		return BreakConfigResult{}, m.configErr
	}
	return BreakConfigResult{
		SessionID:  sessionID,
		BreakPoint: BreakPointInfo{Label: req.Label, Mode: req.Mode, Condition: req.Condition, HitLimit: req.HitLimit},
	}, nil
}

func (m *mockDebugHub) Probes(_ context.Context, sessionID string, req ProbesRequest) (ProbesReport, error) {
	m.lastProbes = req
	return ProbesReport{
		SessionID: sessionID,
		LastSeq:   9,
		Patterns:  req.Enable,
		Records:   []ProbeRecord{{Seq: 9, Label: "cart.add", Fields: []BreakField{{Key: "qty", Kind: "int", Value: "1"}}}},
	}, nil
}

func (m *mockDebugHub) Stack(_ context.Context, sessionID string) (StackReport, error) {
	if m.stackErr != nil {
		return StackReport{}, m.stackErr
	}
	return StackReport{
		SessionID:  sessionID,
		Text:       "goroutine 1 [running]:\nmain.main()\n",
		Goroutines: []GoroutineStack{{ID: 1, State: "running", Frames: []BreakFrame{{Function: "main.main", File: "/src/main.go", Line: 3}}}},
	}, nil
}

func newDebugTestServer(t *testing.T, rt RuntimeHub) (*Server, http.Handler) {
	t.Helper()
	return newObserveTestServer(t, rt)
}

func TestAgentDebugToolsHappyPaths(t *testing.T) {
	hub := &mockDebugHub{}
	_, h := newDebugTestServer(t, hub)

	resp, _, env := callObserveTool(t, h, 1, "fw_breaks", map[string]any{"sessionId": "tab-1", "label": "cart.add", "since": 2, "limit": 3})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_breaks failed: respErr=%+v env=%+v", resp.Error, env)
	}
	data := env["data"].(map[string]any)
	breaks := data["breaks"].([]any)
	first := breaks[0].(map[string]any)
	if len(breaks) != 1 || first["label"] != "cart.add" || first["stack"] == nil || first["causal"] == nil || first["fields"] == nil || data["breakPoints"] == nil {
		t.Errorf("fw_breaks data = %+v, want label, fields, stack and causal events and a breakPoints array", data)
	}
	if want := (BreaksRequest{Label: "cart.add", Since: 2, Limit: 3}); hub.lastBreaks != want {
		t.Errorf("hub got %+v, want %+v", hub.lastBreaks, want)
	}

	resp, _, env = callObserveTool(t, h, 2, "fw_stack", map[string]any{"sessionId": "tab-1"})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_stack failed: respErr=%+v env=%+v", resp.Error, env)
	}
	data = env["data"].(map[string]any)
	if gs := data["goroutines"].([]any); len(gs) != 1 || !strings.Contains(data["text"].(string), "goroutine 1") {
		t.Errorf("fw_stack data = %+v, want one goroutine and the raw text", data)
	}

	// Reads need no lease.
	resp, _, env = callObserveTool(t, h, 3, "fw_probes", map[string]any{"sessionId": "tab-1", "label": "cart.*", "since": 4})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_probes read failed: respErr=%+v env=%+v", resp.Error, env)
	}
	if env["data"].(map[string]any)["lastSeq"] != float64(9) {
		t.Errorf("fw_probes data = %+v, want lastSeq 9", env["data"])
	}
	if want := (ProbesRequest{Label: "cart.*", Since: 4}); !reflect.DeepEqual(hub.lastProbes, want) {
		t.Errorf("hub got %+v, want %+v", hub.lastProbes, want)
	}
}

func TestAgentDebugMutationsNeedLease(t *testing.T) {
	hub := &mockDebugHub{}
	_, h := newDebugTestServer(t, hub)

	tests := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"break_config", "fw_break_config", map[string]any{"label": "cart.add", "mode": "pause"}},
		{"probes enable", "fw_probes", map[string]any{"enable": []any{"cart.*"}}},
		{"probes disable", "fw_probes", map[string]any{"disable": "cart.*"}},
		{"probes disableAll", "fw_probes", map[string]any{"disableAll": true}},
		{"probes reset", "fw_probes", map[string]any{"reset": true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp, _, _ := callObserveTool(t, h, 10, tc.tool, tc.args)
			if resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
				t.Errorf("%s without lease: error = %+v, want code %d", tc.tool, resp.Error, CodeLeaseRequired)
			}
		})
	}
	if (hub.lastConfig != BreakConfigRequest{}) || hub.lastProbes.Mutates() {
		t.Errorf("hub was called without a lease: config=%+v probes=%+v", hub.lastConfig, hub.lastProbes)
	}

	lease := acquireObserveTestLease(t, h)
	resp, _, env := callObserveTool(t, h, 11, "fw_break_config", map[string]any{
		"leaseId": lease, "sessionId": "tab-1", "label": "cart.add", "mode": "pause", "condition": "qty > 1", "hitLimit": 3,
	})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_break_config with lease failed: respErr=%+v env=%+v", resp.Error, env)
	}
	if want := (BreakConfigRequest{Label: "cart.add", Mode: "pause", Condition: "qty > 1", HitLimit: 3}); hub.lastConfig != want {
		t.Errorf("hub got %+v, want %+v", hub.lastConfig, want)
	}
	if bp := env["data"].(map[string]any)["breakPoint"].(map[string]any); bp["mode"] != "pause" || bp["condition"] != "qty > 1" {
		t.Errorf("fw_break_config breakPoint = %+v, want pause with the condition", bp)
	}

	resp, _, env = callObserveTool(t, h, 12, "fw_probes", map[string]any{"leaseId": lease, "enable": "cart.*", "disable": []any{"old.*"}})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_probes enable with lease failed: respErr=%+v env=%+v", resp.Error, env)
	}
	if want := (ProbesRequest{Enable: []string{"cart.*"}, Disable: []string{"old.*"}}); !reflect.DeepEqual(hub.lastProbes, want) {
		t.Errorf("hub got %+v, want %+v", hub.lastProbes, want)
	}
}

func TestAgentDebugToolsRejectBadInput(t *testing.T) {
	hub := &mockDebugHub{configErr: errors.New("[FW-DEVTOOLS-BREAK-CONDITION] condition has no value after ==")}
	_, h := newDebugTestServer(t, hub)
	lease := acquireObserveTestLease(t, h)

	tests := []struct {
		name     string
		tool     string
		args     map[string]any
		wantCode string
	}{
		{"missing label", "fw_break_config", map[string]any{"leaseId": lease, "mode": "off"}, "FW-MCP-INVALID-PARAMS"},
		{"unknown mode", "fw_break_config", map[string]any{"leaseId": lease, "label": "a", "mode": "freeze"}, "FW-MCP-INVALID-PARAMS"},
		{"missing mode", "fw_break_config", map[string]any{"leaseId": lease, "label": "a"}, "FW-MCP-INVALID-PARAMS"},
		{"negative limit", "fw_break_config", map[string]any{"leaseId": lease, "label": "a", "mode": "off", "hitLimit": -2}, "FW-MCP-INVALID-PARAMS"},
		{"browser rejects condition", "fw_break_config", map[string]any{"leaseId": lease, "label": "a", "mode": "off", "condition": "qty =="}, "FW-DEVTOOLS-BREAK-CONDITION"},
		{"probe enable not strings", "fw_probes", map[string]any{"leaseId": lease, "enable": []any{1}}, "FW-MCP-INVALID-PARAMS"},
		{"probe enable wrong type", "fw_probes", map[string]any{"leaseId": lease, "enable": 5}, "FW-MCP-INVALID-PARAMS"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp, _, env := callObserveTool(t, h, 20, tc.tool, tc.args)
			if resp.Error != nil || env["ok"] != false || env["code"] != tc.wantCode {
				t.Errorf("%s = (err %+v, env %+v), want a tool failure with code %s", tc.tool, resp.Error, env, tc.wantCode)
			}
		})
	}
	if (hub.lastConfig != BreakConfigRequest{}) && hub.lastConfig.Label != "a" {
		t.Errorf("hub saw unexpected config %+v", hub.lastConfig)
	}

	hub.stackErr = errors.New("[FW-DEVTOOLS-UNAVAILABLE] devtools.stack is unavailable: build the app with -tags fwdev (fw dev does this)")
	_, _, env := callObserveTool(t, h, 21, "fw_stack", map[string]any{})
	if env["ok"] != false || env["code"] != "FW-DEVTOOLS-UNAVAILABLE" || !strings.Contains(env["message"].(string), "-tags fwdev") {
		t.Errorf("fw_stack error env = %+v, want FW-DEVTOOLS-UNAVAILABLE carrying the browser message", env)
	}

	hub.stackErr = errors.New("session \"s1\" has no active WebSocket connection")
	_, _, env = callObserveTool(t, h, 22, "fw_stack", map[string]any{})
	if env["ok"] != false || env["code"] != "FW-MCP-STACK" {
		t.Errorf("fw_stack transport error env = %+v, want the FW-MCP-STACK fallback code", env)
	}
}

func TestDebugErrCode(t *testing.T) {
	tests := []struct {
		name string
		err  string
		want string
	}{
		{"devtools code", "[FW-DEVTOOLS-BREAK-CONFIG] break mode must be off, record or pause", "FW-DEVTOOLS-BREAK-CONFIG"},
		{"no code", "session has no active WebSocket connection", "FALLBACK"},
		{"unclosed bracket", "[FW-DEVTOOLS-BREAK-CONFIG no close", "FALLBACK"},
		{"lowercase code", "[FW-devtools] text", "FALLBACK"},
		{"bare prefix", "[FW-] text", "FALLBACK"},
		{"not leading", "failed: [FW-DEVTOOLS-UNAVAILABLE] x", "FALLBACK"},
		{"other bracket", "[warn] text", "FALLBACK"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := debugErrCode(errors.New(tc.err), "FALLBACK"); got != tc.want {
				t.Errorf("debugErrCode(%q) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestAgentDebugToolsUnsupportedHub(t *testing.T) {
	_, h := newDebugTestServer(t, &baseOnlyRuntimeHub{})
	for _, tool := range []string{"fw_breaks", "fw_probes", "fw_stack"} {
		_, _, env := callObserveTool(t, h, 30, tool, map[string]any{})
		if env["ok"] != false || env["code"] != "FW-MCP-UNSUPPORTED" {
			t.Errorf("%s on a base hub = %+v, want FW-MCP-UNSUPPORTED", tool, env)
		}
	}
}

func TestStringListArg(t *testing.T) {
	tests := []struct {
		name    string
		raw     any
		want    []string
		wantErr bool
	}{
		{"absent", nil, nil, false},
		{"string", "cart.*", []string{"cart.*"}, false},
		{"blank string", "  ", []string{}, false},
		{"array", []any{"a", " b ", ""}, []string{"a", "b"}, false},
		{"typed array", []string{"a"}, []string{"a"}, false},
		{"number", 3, nil, true},
		{"array with number", []any{"a", 2}, nil, true},
		{"too many", func() any {
			items := make([]any, maxStringListArgs+1)
			for i := range items {
				items[i] = "p"
			}
			return items
		}(), nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{}
			if tc.raw != nil {
				args["k"] = tc.raw
			}
			got, err := stringListArg(args, "k")
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, want error %v", err, tc.wantErr)
			}
			if !tc.wantErr && !reflect.DeepEqual(got, tc.want) && !(len(got) == 0 && len(tc.want) == 0) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestAgentDebugToolsNeverScheduleRebuild pins that changing a break point or a probe does
// not run OnMutate: the dev server answers OnMutate with a rebuild and a page reload,
// which would wipe the page state these tools configure.
func TestAgentDebugToolsNeverScheduleRebuild(t *testing.T) {
	mutated := 0
	srv := New(Options{
		ProjectDir: t.TempDir(),
		Config:     config.Default(),
		MCPToken:   "obs-test-token",
		Runtime:    &mockDebugHub{},
		OnMutate:   func() { mutated++ },
	})
	h := srv.HTTPHandler()
	lease := acquireObserveTestLease(t, h)
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"fw_break_config", map[string]any{"leaseId": lease, "label": "a", "mode": "pause"}},
		{"fw_probes", map[string]any{"leaseId": lease, "enable": "a.*", "reset": true}},
		{"fw_breaks", map[string]any{}},
		{"fw_stack", map[string]any{}},
	}
	for i, c := range calls {
		if _, _, env := callObserveTool(t, h, 40+i, c.tool, c.args); env["ok"] != true {
			t.Fatalf("%s failed: %+v", c.tool, env)
		}
	}
	if mutated != 0 {
		t.Errorf("OnMutate ran %d times, want 0", mutated)
	}
}
