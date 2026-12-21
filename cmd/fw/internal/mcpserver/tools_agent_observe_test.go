package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

type baseOnlyRuntimeHub struct{}

func (b *baseOnlyRuntimeHub) Status() RuntimeStatus                    { return RuntimeStatus{Running: true} }
func (b *baseOnlyRuntimeHub) Sessions() []SessionInfo                  { return nil }
func (b *baseOnlyRuntimeHub) Signals(string) ([]SignalSnapshot, error) { return nil, nil }
func (b *baseOnlyRuntimeHub) GetSignal(string, string) (SignalSnapshot, error) {
	return SignalSnapshot{}, nil
}
func (b *baseOnlyRuntimeHub) SetSignal(context.Context, string, string, any) (SignalSnapshot, error) {
	return SignalSnapshot{}, nil
}
func (b *baseOnlyRuntimeHub) OwnerTree(string) (OwnerNode, error) { return OwnerNode{}, nil }
func (b *baseOnlyRuntimeHub) Navigate(context.Context, string, string) error {
	return nil
}
func (b *baseOnlyRuntimeHub) Reload(context.Context, string, bool) error { return nil }
func (b *baseOnlyRuntimeHub) CausalTrace(string) ([]CausalEvent, error)  { return nil, nil }
func (b *baseOnlyRuntimeHub) CrashReport(string) (*CrashReport, error)   { return nil, nil }

type mockObserveHub struct {
	baseOnlyRuntimeHub

	inspectFn  func(ctx context.Context, sessionID string) (InspectSnapshot, error)
	snapshotFn func(ctx context.Context, sessionID string, includeScreenshot bool) (DOMSnapshot, error)
	whyFn      func(ctx context.Context, sessionID, selector string) (WhyExplanation, error)
	driveFn    func(ctx context.Context, sessionID string, actions []DriveAction) (DriveResult, error)
	profileFn  func(ctx context.Context, sessionID string, opts ProfileRequest) (ProfileReport, error)

	lastWhyTarget string
	lastDriveActs []DriveAction
	lastProfile   ProfileRequest
}

var _ AgentObserveHub = (*mockObserveHub)(nil)

func (m *mockObserveHub) Inspect(ctx context.Context, sessionID string) (InspectSnapshot, error) {
	if m.inspectFn != nil {
		return m.inspectFn(ctx, sessionID)
	}
	return InspectSnapshot{
		SessionID:  sessionID,
		Route:      "/orders?tab=open",
		OwnerCount: 4,
		Signals:    []SignalSnapshot{{Key: "orders.filter", TypeTag: "string", Value: "open"}},
		ScaleProfile: ScaleProfileSnapshot{
			ListCopies: []ListCopyStat{{Key: "orders.rows", Copies: 3, TotalRows: 300, MaxRows: 100}},
			Recomputes: []RecomputeStat{{Name: "filterMemo", Runs: 2, TotalMs: 12.5, MaxMs: 8.2}},
		},
		Memory:     &MemoryStats{HeapAllocBytes: 1024 * 1024, Goroutines: 3},
		Invariants: map[string]any{"ok": true},
	}, nil
}

func (m *mockObserveHub) Snapshot(ctx context.Context, sessionID string, includeScreenshot bool) (DOMSnapshot, error) {
	if m.snapshotFn != nil {
		return m.snapshotFn(ctx, sessionID, includeScreenshot)
	}
	shot := ""
	if includeScreenshot {
		shot = "data:image/png;base64,AAAA"
	}
	return DOMSnapshot{
		SessionID:  sessionID,
		Route:      "/orders",
		RefCount:   2,
		Screenshot: shot,
		Nodes: []DOMSnapshotNode{
			{Ref: "e1", Role: "textbox", Tag: "input", Name: "Search", Value: "abc"},
			{Ref: "e2", Role: "button", Tag: "button", Name: "Submit"},
		},
	}, nil
}

func (m *mockObserveHub) Why(ctx context.Context, sessionID, selector string) (WhyExplanation, error) {
	m.lastWhyTarget = selector
	if m.whyFn != nil {
		return m.whyFn(ctx, sessionID, selector)
	}
	return WhyExplanation{
		SessionID:   sessionID,
		Target:      selector,
		Found:       true,
		Tag:         "button",
		Role:        "button",
		Owner:       &OwnerMeta{ID: 7, Name: "OrderPanel", BindCount: 2, Signals: []string{"orders.total"}},
		Causal:      []CausalEvent{{Kind: "signal.set", Target: "orders.total", Detail: "42 -> 99"}},
		Explanation: "Owned by OrderPanel (#7); updated by signal.set(orders.total: 42 -> 99).",
	}, nil
}

func (m *mockObserveHub) Drive(ctx context.Context, sessionID string, actions []DriveAction) (DriveResult, error) {
	m.lastDriveActs = append([]DriveAction(nil), actions...)
	if m.driveFn != nil {
		return m.driveFn(ctx, sessionID, actions)
	}
	steps := make([]DriveStepResult, 0, len(actions))
	for i, a := range actions {
		tgt := a.Selector
		if a.Ref != "" {
			tgt = "ref:" + a.Ref
		}
		steps = append(steps, DriveStepResult{Index: i, Type: a.Type, Target: tgt, Passed: true, DurationMs: 5})
	}
	return DriveResult{SessionID: sessionID, Passed: true, DurationMs: int64(len(actions) * 5), Route: "/orders", Steps: steps}, nil
}

func (m *mockObserveHub) Profile(ctx context.Context, sessionID string, opts ProfileRequest) (ProfileReport, error) {
	m.lastProfile = opts
	if m.profileFn != nil {
		return m.profileFn(ctx, sessionID, opts)
	}
	return ProfileReport{
		SessionID: sessionID,
		Route:     "/orders",
		Reset:     opts.Reset,
		TopWatchers: []RecomputeStat{
			{Name: "renderTable", Runs: 4, TotalMs: 42.1, MaxMs: 18.4},
		},
		TopListCopies: []ListCopyStat{
			{Key: "orders.rows", Copies: 8, TotalRows: 1200, MaxRows: 150},
		},
	}, nil
}

func newObserveTestServer(t *testing.T, rt RuntimeHub) (*Server, http.Handler) {
	t.Helper()
	srv := New(Options{
		ProjectDir: t.TempDir(),
		Config:     config.Default(),
		MCPToken:   "obs-test-token",
		Runtime:    rt,
	})
	srv.registerAgentObserveTools()
	return srv, srv.HTTPHandler()
}

func callObserveTool(t *testing.T, h http.Handler, id int, name string, args map[string]any) (rpcResponse, mcpToolCallResult, map[string]any) {
	t.Helper()
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer obs-test-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("%s HTTP status = %d, want 200 (body=%s)", name, rec.Code, rec.Body.String())
	}
	var resp rpcResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal rpc response: %v", err)
	}
	var res mcpToolCallResult
	var env map[string]any
	if resp.Error == nil {
		b, _ := json.Marshal(resp.Result)
		if err := json.Unmarshal(b, &res); err != nil {
			t.Fatalf("unmarshal tool result: %v", err)
		}
		if len(res.Content) > 0 {
			_ = json.Unmarshal([]byte(res.Content[0].Text), &env)
		}
	}
	return resp, res, env
}

func acquireObserveTestLease(t *testing.T, h http.Handler) string {
	t.Helper()
	resp, _, env := callObserveTool(t, h, 999, "fw_lease_acquire", map[string]any{
		"holder": "agent-test",
		"ttlSec": 60,
	})
	if resp.Error != nil {
		t.Fatalf("fw_lease_acquire rpc error: %+v", resp.Error)
	}
	data, _ := env["data"].(map[string]any)
	leaseID, _ := data["leaseId"].(string)
	if leaseID == "" {
		t.Fatalf("expected leaseId, got %+v", env)
	}
	return leaseID
}

func TestAgentObserveToolsHappyPaths(t *testing.T) {
	hub := &mockObserveHub{}
	_, h := newObserveTestServer(t, hub)

	// fw_inspect
	resp, _, env := callObserveTool(t, h, 1, "fw_inspect", map[string]any{"sessionId": "tab-1"})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_inspect failed: respErr=%+v env=%+v", resp.Error, env)
	}
	data := env["data"].(map[string]any)
	if data["route"] != "/orders?tab=open" || data["ownerCount"] != float64(4) {
		t.Fatalf("unexpected fw_inspect data: %+v", data)
	}

	// fw_snapshot
	resp, _, env = callObserveTool(t, h, 2, "fw_snapshot", map[string]any{"sessionId": "tab-1", "includeScreenshot": true})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_snapshot failed: respErr=%+v env=%+v", resp.Error, env)
	}
	data = env["data"].(map[string]any)
	if data["refCount"] != float64(2) || data["screenshot"] != "data:image/png;base64,AAAA" {
		t.Fatalf("unexpected fw_snapshot data: %+v", data)
	}

	// fw_why with CSS selector
	resp, _, env = callObserveTool(t, h, 3, "fw_why", map[string]any{"sessionId": "tab-1", "selector": "#save-btn"})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_why selector failed: respErr=%+v env=%+v", resp.Error, env)
	}
	if hub.lastWhyTarget != "#save-btn" {
		t.Fatalf("fw_why target = %q, want #save-btn", hub.lastWhyTarget)
	}

	// fw_why with ref ID
	resp, _, env = callObserveTool(t, h, 4, "fw_why", map[string]any{"sessionId": "tab-1", "ref": "e2"})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_why ref failed: respErr=%+v env=%+v", resp.Error, env)
	}
	if hub.lastWhyTarget != "ref:e2" {
		t.Fatalf("fw_why ref target = %q, want ref:e2", hub.lastWhyTarget)
	}

	// fw_profile read-only (no lease needed) returns BOTH structured JSON and actionable text summary.
	resp, res, env := callObserveTool(t, h, 5, "fw_profile", map[string]any{"sessionId": "tab-1", "reset": true, "topN": 5})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_profile read-only failed: respErr=%+v env=%+v", resp.Error, env)
	}
	if len(res.Content) < 2 {
		t.Fatalf("expected fw_profile to return structured JSON and summary text blocks, got %d", len(res.Content))
	}
	summary := res.Content[1].Text
	for _, want := range []string{"renderTable", "18.40ms", "orders.rows", "copies=8", "Hint:"} {
		if !strings.Contains(summary, want) {
			t.Errorf("fw_profile summary missing %q: %s", want, summary)
		}
	}
	if !hub.lastProfile.Reset || hub.lastProfile.TopN != 5 {
		t.Fatalf("unexpected ProfileRequest passed to hub: %+v", hub.lastProfile)
	}

	// Acquire lease for mutating calls.
	leaseID := acquireObserveTestLease(t, h)

	// fw_drive
	resp, _, env = callObserveTool(t, h, 6, "fw_drive", map[string]any{
		"leaseId":   leaseID,
		"sessionId": "tab-1",
		"actions": []map[string]any{
			{"type": "type", "ref": "e1", "text": "invoice"},
			{"type": "click", "ref": "e2"},
			{"type": "assertText", "selector": "#result", "text": "invoice"},
			{"type": "assertNoErrors"},
		},
	})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_drive failed: respErr=%+v env=%+v", resp.Error, env)
	}
	if len(hub.lastDriveActs) != 4 {
		t.Fatalf("expected 4 actions delivered, got %d", len(hub.lastDriveActs))
	}

	// fw_profile with actions + valid lease succeeds.
	resp, _, env = callObserveTool(t, h, 7, "fw_profile", map[string]any{
		"leaseId":   leaseID,
		"sessionId": "tab-1",
		"actions": []map[string]any{
			{"type": "click", "ref": "e2"},
		},
	})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("fw_profile with actions failed: respErr=%+v env=%+v", resp.Error, env)
	}
	if len(hub.lastProfile.Actions) != 1 {
		t.Fatalf("expected 1 action in profile request, got %d", len(hub.lastProfile.Actions))
	}
}

func TestAgentObserveToolsLeaseAndErrorPaths(t *testing.T) {
	hub := &mockObserveHub{
		inspectFn: func(context.Context, string) (InspectSnapshot, error) {
			return InspectSnapshot{}, errors.New("session offline")
		},
		snapshotFn: func(context.Context, string, bool) (DOMSnapshot, error) {
			return DOMSnapshot{}, errors.New("dom unavailable")
		},
		whyFn: func(context.Context, string, string) (WhyExplanation, error) {
			return WhyExplanation{}, errors.New("why failed")
		},
		driveFn: func(context.Context, string, []DriveAction) (DriveResult, error) {
			return DriveResult{}, errors.New("drive failed")
		},
		profileFn: func(context.Context, string, ProfileRequest) (ProfileReport, error) {
			return ProfileReport{}, errors.New("profile failed")
		},
	}
	_, h := newObserveTestServer(t, hub)

	// fw_drive requires active write lease.
	resp, _, _ := callObserveTool(t, h, 1, "fw_drive", map[string]any{
		"sessionId": "tab-1",
		"actions":   []map[string]any{{"type": "click", "ref": "e1"}},
	})
	if resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
		t.Fatalf("expected CodeLeaseRequired for fw_drive without lease, got %+v", resp.Error)
	}

	// fw_profile with actions requires active write lease.
	resp, _, _ = callObserveTool(t, h, 2, "fw_profile", map[string]any{
		"sessionId": "tab-1",
		"actions":   []map[string]any{{"type": "click", "ref": "e1"}},
	})
	if resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
		t.Fatalf("expected CodeLeaseRequired for fw_profile with actions and no lease, got %+v", resp.Error)
	}

	// Missing selector/ref on fw_why.
	resp, _, env := callObserveTool(t, h, 3, "fw_why", map[string]any{"sessionId": "tab-1"})
	if resp.Error != nil || env["code"] != "FW-MCP-INVALID-PARAMS" {
		t.Fatalf("expected FW-MCP-INVALID-PARAMS for fw_why without target, got respErr=%+v env=%+v", resp.Error, env)
	}

	// Hub errors surface cleanly.
	_, _, env = callObserveTool(t, h, 4, "fw_inspect", map[string]any{"sessionId": "tab-1"})
	if env["code"] != "FW-MCP-INSPECT" {
		t.Fatalf("expected FW-MCP-INSPECT, got %+v", env)
	}
	_, _, env = callObserveTool(t, h, 5, "fw_snapshot", map[string]any{"sessionId": "tab-1"})
	if env["code"] != "FW-MCP-SNAPSHOT" {
		t.Fatalf("expected FW-MCP-SNAPSHOT, got %+v", env)
	}
	_, _, env = callObserveTool(t, h, 6, "fw_why", map[string]any{"sessionId": "tab-1", "selector": "#x"})
	if env["code"] != "FW-MCP-WHY" {
		t.Fatalf("expected FW-MCP-WHY, got %+v", env)
	}
	_, _, env = callObserveTool(t, h, 7, "fw_profile", map[string]any{"sessionId": "tab-1"})
	if env["code"] != "FW-MCP-PROFILE" {
		t.Fatalf("expected FW-MCP-PROFILE, got %+v", env)
	}

	leaseID := acquireObserveTestLease(t, h)

	// Empty actions rejected on fw_drive.
	_, _, env = callObserveTool(t, h, 8, "fw_drive", map[string]any{"leaseId": leaseID, "actions": []any{}})
	if env["code"] != "FW-MCP-INVALID-PARAMS" {
		t.Fatalf("expected FW-MCP-INVALID-PARAMS for empty drive actions, got %+v", env)
	}

	// Drive hub error surfaced cleanly.
	_, _, env = callObserveTool(t, h, 9, "fw_drive", map[string]any{
		"leaseId": leaseID,
		"actions": []map[string]any{{"type": "click", "ref": "e1"}},
	})
	if env["code"] != "FW-MCP-DRIVE" {
		t.Fatalf("expected FW-MCP-DRIVE, got %+v", env)
	}
}

func TestAgentObserveToolsUnsupportedHubAndOfflineForward(t *testing.T) {
	// Base-only RuntimeHub keeps backward compatibility and reports FW-MCP-UNSUPPORTED.
	_, h := newObserveTestServer(t, &baseOnlyRuntimeHub{})
	leaseID := acquireObserveTestLease(t, h)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"fw_inspect", map[string]any{}},
		{"fw_snapshot", map[string]any{}},
		{"fw_why", map[string]any{"selector": "#app"}},
		{"fw_drive", map[string]any{"leaseId": leaseID, "actions": []map[string]any{{"type": "click", "ref": "e1"}}}},
		{"fw_profile", map[string]any{}},
	} {
		_, _, env := callObserveTool(t, h, 1, tc.name, tc.args)
		if env["code"] != "FW-MCP-UNSUPPORTED" {
			t.Errorf("%s on baseOnlyRuntimeHub: got %+v, want FW-MCP-UNSUPPORTED", tc.name, env)
		}
	}

	// Nil Runtime attempts forwardRuntimeTool -> offline error.
	_, offlineH := newObserveTestServer(t, nil)
	resp, _, _ := callObserveTool(t, offlineH, 2, "fw_inspect", map[string]any{})
	if resp.Error == nil || resp.Error.Code != CodeDevServerOffline {
		t.Fatalf("expected CodeDevServerOffline when Runtime==nil, got %+v", resp.Error)
	}
}

// TestDrivingThePageNeverSchedulesRebuild pins that fw_drive and fw_profile with
// actions do not run OnMutate. The dev server answers OnMutate with a rebuild and a
// hot swap, so the page would reload right after the agent's click and lose the state
// the click made. Both tools still need the write lease.
func TestDrivingThePageNeverSchedulesRebuild(t *testing.T) {
	mutated := 0
	hub := &mockObserveHub{}
	srv := New(Options{
		ProjectDir: t.TempDir(),
		Config:     config.Default(),
		MCPToken:   "obs-test-token",
		Runtime:    hub,
		OnMutate:   func() { mutated++ },
	})
	srv.registerAgentObserveTools()
	h := srv.HTTPHandler()
	actions := []map[string]any{{"type": "click", "ref": "e1"}, {"type": "hover", "selector": "#menu"}}

	for i, tool := range []string{"fw_drive", "fw_profile"} {
		_, _, env := callObserveTool(t, h, 50+i, tool, map[string]any{"sessionId": "tab-1", "actions": actions})
		if resp, _, _ := callObserveTool(t, h, 60+i, tool, map[string]any{"sessionId": "tab-1", "actions": actions}); resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
			t.Errorf("%s without a lease: error = %+v, want CodeLeaseRequired (env %+v)", tool, resp.Error, env)
		}
	}
	if mutated != 0 {
		t.Fatalf("OnMutate ran %d times for calls that had no lease, want 0", mutated)
	}

	lease := acquireObserveTestLease(t, h)
	for i, tool := range []string{"fw_drive", "fw_profile"} {
		_, _, env := callObserveTool(t, h, 70+i, tool, map[string]any{"leaseId": lease, "sessionId": "tab-1", "actions": actions})
		if env["ok"] != true {
			t.Fatalf("%s with a lease failed: %+v", tool, env)
		}
	}
	if len(hub.lastDriveActs) != 2 || hub.lastDriveActs[1].Type != "hover" {
		t.Errorf("fw_drive delivered %+v, want both actions", hub.lastDriveActs)
	}
	if mutated != 0 {
		t.Errorf("OnMutate ran %d times, want 0: driving the page is not a source change", mutated)
	}
}
