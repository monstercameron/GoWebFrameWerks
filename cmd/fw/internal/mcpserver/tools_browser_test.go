package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type codedErr struct{ code, msg string }

func (e *codedErr) Error() string  { return e.msg }
func (e *codedErr) FWCode() string { return e.code }

type mockBrowserHub struct {
	mockObserveHub

	openReq BrowserOpenRequest
	openErr error
	closed  string
	closeEr error
	list    []BrowserInfo
}

var _ BrowserHub = (*mockBrowserHub)(nil)

func (m *mockBrowserHub) OpenBrowser(_ context.Context, req BrowserOpenRequest) (BrowserInfo, error) {
	m.openReq = req
	if m.openErr != nil {
		return BrowserInfo{}, m.openErr
	}
	return BrowserInfo{SessionID: "sess-1", BrowserID: "br-1", PID: 42, URL: "http://127.0.0.1:3000/", Mode: "port", Viewport: req.Viewport}, nil
}

func (m *mockBrowserHub) CloseBrowser(_ context.Context, id string) error {
	m.closed = id
	return m.closeEr
}

func (m *mockBrowserHub) ListBrowsers(context.Context) ([]BrowserInfo, error) { return m.list, nil }

func TestBrowserToolsOpenCloseList(t *testing.T) {
	hub := &mockBrowserHub{}
	_, h := newObserveTestServer(t, hub)
	// Opening and closing need a write lease; listing does not.
	if resp, _, _ := callObserveTool(t, h, 2, "fw_browser_open", map[string]any{}); resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
		t.Fatalf("open without a lease got %+v, want CodeLeaseRequired", resp.Error)
	}
	if resp, _, _ := callObserveTool(t, h, 3, "fw_browser_close", map[string]any{"sessionId": "x"}); resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
		t.Fatalf("close without a lease got %+v, want CodeLeaseRequired", resp.Error)
	}
	if resp, _, env := callObserveTool(t, h, 4, "fw_browser_list", map[string]any{}); resp.Error != nil || env["ok"] != true {
		t.Fatalf("list got %+v / %+v, want an empty success", resp.Error, env)
	} else if list, _ := env["data"].(map[string]any)["browsers"].([]any); list == nil || len(list) != 0 {
		t.Fatalf("list = %v, want an empty array (not null)", env["data"])
	}

	leaseID := acquireObserveTestLease(t, h)
	resp, _, env := callObserveTool(t, h, 5, "fw_browser_open", map[string]any{
		"leaseId":       leaseID,
		"url":           " /about ",
		"viewport":      map[string]any{"width": 640, "height": 480},
		"locale":        "de-DE",
		"colorScheme":   "dark",
		"reducedMotion": true,
		"timeoutMs":     1500,
	})
	if resp.Error != nil || env["ok"] != true {
		t.Fatalf("open got %+v / %+v", resp.Error, env)
	}
	if data := env["data"].(map[string]any); data["sessionId"] != "sess-1" || data["pid"] != float64(42) {
		t.Errorf("open data = %v, want the hub's BrowserInfo", data)
	}
	want := BrowserOpenRequest{URL: "/about", Viewport: &BrowserViewport{Width: 640, Height: 480}, Locale: "de-DE", ColorScheme: "dark", ReducedMotion: true, TimeoutMs: 1500}
	if got := hub.openReq; got.URL != want.URL || got.Locale != want.Locale || got.ColorScheme != want.ColorScheme ||
		!got.ReducedMotion || got.TimeoutMs != want.TimeoutMs || got.Viewport == nil || *got.Viewport != *want.Viewport {
		t.Errorf("hub got request %+v, want %+v", got, want)
	}

	hub.list = []BrowserInfo{{SessionID: "sess-1"}}
	if _, _, env := callObserveTool(t, h, 6, "fw_browser_list", map[string]any{}); len(env["data"].(map[string]any)["browsers"].([]any)) != 1 {
		t.Errorf("list = %v, want one browser", env["data"])
	}

	if _, _, env := callObserveTool(t, h, 7, "fw_browser_close", map[string]any{"leaseId": leaseID, "sessionId": "sess-1"}); env["ok"] != true || hub.closed != "sess-1" {
		t.Errorf("close got %+v, hub closed %q; want success for sess-1", env, hub.closed)
	}
}

func TestBrowserToolErrors(t *testing.T) {
	hub := &mockBrowserHub{}
	_, h := newObserveTestServer(t, hub)
	leaseID := acquireObserveTestLease(t, h)
	open := func(args map[string]any) map[string]any {
		t.Helper()
		args["leaseId"] = leaseID
		_, _, env := callObserveTool(t, h, 1, "fw_browser_open", args)
		return env
	}

	tests := []struct {
		name string
		args map[string]any
		err  error
		want string
	}{
		{"bad color scheme", map[string]any{"colorScheme": "sepia"}, nil, "FW-MCP-INVALID-PARAMS"},
		{"viewport without height", map[string]any{"viewport": map[string]any{"width": 100}}, nil, "FW-MCP-INVALID-PARAMS"},
		{"negative viewport", map[string]any{"viewport": map[string]any{"width": -1, "height": 5}}, nil, "FW-MCP-INVALID-PARAMS"},
		{"coded error keeps its code", map[string]any{}, &codedErr{"FW-BROWSER-LIMIT", "too many"}, "FW-BROWSER-LIMIT"},
		{"wrapped coded error keeps its code", map[string]any{}, errors.Join(errors.New("ctx"), &codedErr{"FW-CDP-TIMEOUT", "slow"}), "FW-CDP-TIMEOUT"},
		{"plain error falls back", map[string]any{}, errors.New("boom"), "FW-BROWSER-LAUNCH"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hub.openErr = tc.err
			if env := open(tc.args); env["ok"] != false || env["code"] != tc.want {
				t.Fatalf("got %+v, want code %s", env, tc.want)
			}
		})
	}

	if _, _, env := callObserveTool(t, h, 2, "fw_browser_close", map[string]any{"leaseId": leaseID}); env["code"] != "FW-MCP-INVALID-PARAMS" {
		t.Errorf("close without sessionId got %+v, want FW-MCP-INVALID-PARAMS", env)
	}
	hub.closeEr = &codedErr{"FW-BROWSER-UNKNOWN", "no such browser"}
	if _, _, env := callObserveTool(t, h, 3, "fw_browser_close", map[string]any{"leaseId": leaseID, "sessionId": "nope"}); env["code"] != "FW-BROWSER-UNKNOWN" {
		t.Errorf("close of an unknown session got %+v, want FW-BROWSER-UNKNOWN", env)
	}
}

func TestBrowserToolsUnsupportedAndOffline(t *testing.T) {
	_, h := newObserveTestServer(t, &baseOnlyRuntimeHub{})
	leaseID := acquireObserveTestLease(t, h)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"fw_browser_open", map[string]any{"leaseId": leaseID}},
		{"fw_browser_close", map[string]any{"leaseId": leaseID, "sessionId": "x"}},
		{"fw_browser_list", map[string]any{}},
	} {
		if _, _, env := callObserveTool(t, h, 1, tc.name, tc.args); env["code"] != "FW-MCP-UNSUPPORTED" {
			t.Errorf("%s on a base-only hub got %+v, want FW-MCP-UNSUPPORTED", tc.name, env)
		}
	}
	_, offline := newObserveTestServer(t, nil)
	for _, name := range []string{"fw_browser_open", "fw_browser_close", "fw_browser_list"} {
		if resp, _, _ := callObserveTool(t, offline, 2, name, map[string]any{}); resp.Error == nil || resp.Error.Code != CodeDevServerOffline {
			t.Errorf("%s with no dev server got %+v, want CodeDevServerOffline", name, resp.Error)
		}
	}
}

func TestSnapshotKeepsCodedErrors(t *testing.T) {
	hub := &mockBrowserHub{}
	hub.snapshotFn = func(context.Context, string, bool) (DOMSnapshot, error) {
		return DOMSnapshot{}, &codedErr{"FW-BROWSER-NOT-MANAGED", "manual tab"}
	}
	_, h := newObserveTestServer(t, hub)
	if _, _, env := callObserveTool(t, h, 1, "fw_snapshot", map[string]any{"sessionId": "t", "includeScreenshot": true}); env["code"] != "FW-BROWSER-NOT-MANAGED" {
		t.Errorf("got %+v, want FW-BROWSER-NOT-MANAGED", env)
	}
}

// TestRemoteHubBridgesObserveAndBrowserTools runs the stdio bridge against a
// dev server whose runtime is a mock, so every RemoteHub method that fw mcp
// relies on is checked end to end over HTTP.
func TestRemoteHubBridgesObserveAndBrowserTools(t *testing.T) {
	const token = "remote-bridge-token-256bit"
	mock := &mockBrowserHub{}
	srv := New(Options{ProjectDir: t.TempDir(), MCPToken: token, Runtime: mock})
	mux := http.NewServeMux()
	mux.Handle("/_fw/mcp", srv.HTTPHandler())
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	clientDir := t.TempDir()
	writeDevDiscoveryFile(t, clientDir, DevDiscovery{Addr: strings.TrimPrefix(ts.URL, "http://"), MCPURL: ts.URL + "/_fw/mcp", MCPToken: token})
	hub := NewRemoteHub(clientDir)
	ctx := context.Background()

	if snap, err := hub.Inspect(ctx, "tab-1"); err != nil || snap.SessionID != "tab-1" || snap.OwnerCount != 4 {
		t.Errorf("Inspect got %+v, %v", snap, err)
	}
	if _, err := hub.Snapshot(ctx, "tab-1", true); err != nil {
		t.Errorf("Snapshot: %v", err)
	}
	if _, err := hub.Why(ctx, "tab-1", "ref:e7"); err != nil || mock.lastWhyTarget != "ref:e7" {
		t.Errorf("Why(ref) got target %q, %v; want ref:e7", mock.lastWhyTarget, err)
	}
	if _, err := hub.Why(ctx, "tab-1", "#save"); err != nil || mock.lastWhyTarget != "#save" {
		t.Errorf("Why(selector) got target %q, %v; want #save", mock.lastWhyTarget, err)
	}
	if res, err := hub.Drive(ctx, "tab-1", []DriveAction{{Type: "click", Ref: "e1"}}); err != nil || len(mock.lastDriveActs) != 1 || !res.Passed {
		t.Errorf("Drive got %+v, %v; hub saw %v", res, err, mock.lastDriveActs)
	}
	if _, err := hub.Profile(ctx, "tab-1", ProfileRequest{TopN: 3}); err != nil || len(mock.lastProfile.Actions) != 0 {
		t.Errorf("Profile without actions: %v (hub saw %+v)", err, mock.lastProfile)
	}
	if _, err := hub.Profile(ctx, "tab-1", ProfileRequest{Reset: true, TopN: 3, Actions: []DriveAction{{Type: "click", Ref: "e2"}}}); err != nil ||
		len(mock.lastProfile.Actions) != 1 || !mock.lastProfile.Reset {
		t.Errorf("Profile with actions: %v (hub saw %+v)", err, mock.lastProfile)
	}

	info, err := hub.OpenBrowser(ctx, BrowserOpenRequest{URL: "/x", Viewport: &BrowserViewport{Width: 10, Height: 20}, Locale: "fr", ColorScheme: "light", ReducedMotion: true, TimeoutMs: 900})
	if err != nil || info.SessionID != "sess-1" {
		t.Fatalf("OpenBrowser got %+v, %v", info, err)
	}
	if r := mock.openReq; r.URL != "/x" || r.Viewport == nil || r.Viewport.Height != 20 || r.Locale != "fr" || r.ColorScheme != "light" || !r.ReducedMotion || r.TimeoutMs != 900 {
		t.Errorf("dev server got request %+v, want every field forwarded", r)
	}
	mock.list = []BrowserInfo{{SessionID: "sess-1"}}
	if list, err := hub.ListBrowsers(ctx); err != nil || len(list) != 1 {
		t.Errorf("ListBrowsers got %+v, %v", list, err)
	}
	if err := hub.CloseBrowser(ctx, "sess-1"); err != nil || mock.closed != "sess-1" {
		t.Errorf("CloseBrowser: %v (hub closed %q)", err, mock.closed)
	}

	// A failing tool keeps its canonical code through the bridge.
	mock.openErr = &codedErr{"FW-BROWSER-LIMIT", "too many"}
	_, err = hub.OpenBrowser(ctx, BrowserOpenRequest{})
	var coded interface{ FWCode() string }
	if !errors.As(err, &coded) || coded.FWCode() != "FW-BROWSER-LIMIT" {
		t.Errorf("OpenBrowser error %v, want code FW-BROWSER-LIMIT", err)
	}
	var remote *RemoteToolError
	if !errors.As(err, &remote) || !strings.Contains(remote.Error(), "too many") {
		t.Errorf("error %v is not a RemoteToolError carrying the message", err)
	}
}
