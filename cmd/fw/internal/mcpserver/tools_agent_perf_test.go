package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/perf"
)

type mockPerfHub struct {
	mockBrowserHub
	trace   TraceRequest
	profile CPUProfileRequest
	err     error
}

func (m *mockPerfHub) Trace(_ context.Context, sid string, req TraceRequest) (TraceReport, error) {
	m.trace = req
	return TraceReport{SessionID: sid, Path: "trace.json", TraceSummary: perf.TraceSummary{Events: 7}}, m.err
}

func (m *mockPerfHub) CPUProfile(_ context.Context, sid string, req CPUProfileRequest) (CPUProfileReport, error) {
	m.profile = req
	return CPUProfileReport{SessionID: sid, Path: "cpu.pb.gz"}, m.err
}

func (m *mockPerfHub) Metrics(_ context.Context, sid string) (perf.Metrics, error) {
	return perf.Metrics{SessionID: sid, Runtime: map[string]float64{"Nodes": 3}}, m.err
}

func TestPerfToolArguments(t *testing.T) {
	hub := &mockPerfHub{}
	_, h := newObserveTestServer(t, hub)
	leaseID := acquireObserveTestLease(t, h)
	actions := []any{map[string]any{"type": "click", "selector": "#go"}}

	tests := []struct {
		name, tool string
		args       map[string]any
		code       string
	}{
		{"trace read-only", "fw_trace", map[string]any{"durationMs": 100, "categories": []any{"loading", ""}}, ""},
		{"trace with actions", "fw_trace", map[string]any{"leaseId": leaseID, "actions": actions, "cpuThrottle": 4, "network": "slow-4g"}, ""},
		{"profile", "fw_cpu_profile", map[string]any{"leaseId": leaseID, "actions": actions, "topN": 3}, ""},
		{"metrics", "fw_metrics", map[string]any{}, ""},
		{"bad throttle", "fw_trace", map[string]any{"cpuThrottle": 101}, perf.CodeRecord},
		{"bad network", "fw_cpu_profile", map[string]any{"network": "5g"}, perf.CodeRecord},
		{"too long", "fw_trace", map[string]any{"durationMs": 60001}, perf.CodeRecord},
		{"bad actions", "fw_cpu_profile", map[string]any{"actions": "click"}, "FW-MCP-INVALID-PARAMS"},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, env := callObserveTool(t, h, i+1, tc.tool, tc.args)
			if code, _ := env["code"].(string); code != tc.code {
				t.Errorf("got %+v, want code %q", env, tc.code)
			}
		})
	}
	if hub.trace.CPUThrottle != 4 || hub.trace.Network != "slow-4g" || len(hub.trace.Actions) != 1 {
		t.Errorf("got trace request %+v, want the throttles and one action", hub.trace)
	}
	if hub.profile.TopN != 3 || len(hub.profile.Actions) != 1 {
		t.Errorf("got profile request %+v, want topN 3 and one action", hub.profile)
	}

	t.Run("actions need the lease", func(t *testing.T) {
		for _, tool := range []string{"fw_trace", "fw_cpu_profile"} {
			if resp, _, _ := callObserveTool(t, h, 20, tool, map[string]any{"actions": actions}); resp.Error == nil {
				t.Errorf("%s without a lease: got %+v, want an error", tool, resp)
			}
		}
	})
	t.Run("coded hub errors pass through", func(t *testing.T) {
		hub.err = &codedErr{"FW-BROWSER-NOT-MANAGED", "manual tab"}
		for _, tool := range []string{"fw_trace", "fw_cpu_profile", "fw_metrics"} {
			if _, _, env := callObserveTool(t, h, 30, tool, map[string]any{}); env["code"] != "FW-BROWSER-NOT-MANAGED" {
				t.Errorf("%s: got %+v, want FW-BROWSER-NOT-MANAGED", tool, env)
			}
		}
	})
}

func TestPerfToolsUnsupportedAndOffline(t *testing.T) {
	_, h := newObserveTestServer(t, &baseOnlyRuntimeHub{})
	_, offline := newObserveTestServer(t, nil)
	for _, name := range []string{"fw_trace", "fw_cpu_profile", "fw_metrics"} {
		if _, _, env := callObserveTool(t, h, 1, name, map[string]any{}); env["code"] != "FW-MCP-UNSUPPORTED" {
			t.Errorf("%s on a base-only hub got %+v, want FW-MCP-UNSUPPORTED", name, env)
		}
		if resp, _, _ := callObserveTool(t, offline, 2, name, map[string]any{}); resp.Error == nil || resp.Error.Code != CodeDevServerOffline {
			t.Errorf("%s with no dev server got %+v, want CodeDevServerOffline", name, resp.Error)
		}
	}
}

func TestRemoteHubBridgesPerfTools(t *testing.T) {
	const token = "remote-bridge-token-256bit"
	mock := &mockPerfHub{}
	srv := New(Options{ProjectDir: t.TempDir(), MCPToken: token, Runtime: mock})
	mux := http.NewServeMux()
	mux.Handle("/_fw/mcp", srv.HTTPHandler())
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	clientDir := t.TempDir()
	writeDevDiscoveryFile(t, clientDir, DevDiscovery{Addr: strings.TrimPrefix(ts.URL, "http://"), MCPURL: ts.URL + "/_fw/mcp", MCPToken: token})
	hub := NewRemoteHub(clientDir)
	ctx := context.Background()

	req := TraceRequest{RecordOptions: RecordOptions{Actions: []DriveAction{{Type: "click", Ref: "e1"}}, CPUThrottle: 2}, Categories: []string{"loading"}}
	if rep, err := hub.Trace(ctx, "tab-1", req); err != nil || rep.Events != 7 || mock.trace.CPUThrottle != 2 || len(mock.trace.Categories) != 1 {
		t.Errorf("Trace got %+v, %v; hub saw %+v", rep, err, mock.trace)
	}
	if rep, err := hub.CPUProfile(ctx, "tab-1", CPUProfileRequest{TopN: 4}); err != nil || rep.Path != "cpu.pb.gz" || mock.profile.TopN != 4 {
		t.Errorf("CPUProfile got %+v, %v; hub saw %+v", rep, err, mock.profile)
	}
	if m, err := hub.Metrics(ctx, "tab-1"); err != nil || m.SessionID != "tab-1" || m.Runtime["Nodes"] != 3 {
		t.Errorf("Metrics got %+v, %v", m, err)
	}
}
