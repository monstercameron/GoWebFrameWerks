package devserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// stopLimit is how long a dev server with browsers may take to stop. Package cdp
// gives one browser up to 95 s on a loaded Windows machine.
const stopLimit = 2 * time.Minute

// startedServer is a dev server running on an ephemeral loopback port.
type startedServer struct {
	srv    *Server
	dir    string
	root   string
	cancel context.CancelFunc
	done   chan error
	info   DevRuntimeInfo
}

// startDevServer starts a dev server in a fresh project directory with
// profiles under a fresh root, and stops it on cleanup.
func startDevServer(t *testing.T, maxBrowsers int) *startedServer {
	t.Helper()
	return startDevServerIn(t, t.TempDir(), maxBrowsers)
}

// startDevServerWithRoot starts a dev server whose browser profiles live under root.
func startDevServerWithRoot(t *testing.T, root string) *startedServer {
	t.Helper()
	return startDevServerIn(t, root, 0)
}

func startDevServerIn(t *testing.T, root string, maxBrowsers int) *startedServer {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	cfg.Dev.MaxBrowsers = maxBrowsers
	return startServer(t, Options{ProjectDir: dir, Config: cfg, BrowserProfileRoot: root})
}

// startServer runs a dev server with opts and stops it on cleanup.
func startServer(t *testing.T, opts Options) *startedServer {
	t.Helper()
	dir, root := opts.ProjectDir, opts.BrowserProfileRoot
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ss := &startedServer{srv: srv, dir: dir, root: root, cancel: cancel, done: make(chan error, 1)}
	go func() { ss.done <- srv.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-ss.done:
		case <-time.After(stopLimit):
			t.Errorf("dev server did not stop within %v of cancel", stopLimit)
		}
	})

	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for {
		if raw, err := os.ReadFile(filepath.Join(dir, ".fw", "dev.json")); err == nil && json.Unmarshal(raw, &ss.info) == nil && ss.info.Port > 0 {
			return ss
		}
		select {
		case <-deadline:
			t.Fatalf("dev.json was not written")
		case <-tick.C:
		}
	}
}

// stop cancels the server and waits for Start to return.
func (ss *startedServer) stop(t *testing.T) {
	t.Helper()
	ss.cancel()
	select {
	case err := <-ss.done:
		if err != nil {
			t.Fatalf("Start returned %v after cancel", err)
		}
		ss.done <- nil
	case <-time.After(stopLimit):
		t.Fatalf("dev server did not stop within %v of cancel", stopLimit)
	}
}

// tool calls an MCP tool over HTTP like an agent would, and returns the
// decoded envelope.
func (ss *startedServer) tool(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	req, _ := http.NewRequest(http.MethodPost, "http://"+ss.info.Addr+"/_fw/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+ss.info.MCPToken)
	resp, err := (&http.Client{Timeout: 90 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var rpc struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &rpc); err != nil {
		t.Fatalf("%s: decode %s: %v", name, raw, err)
	}
	if rpc.Error != nil {
		t.Fatalf("%s: rpc error %s", name, rpc.Error.Message)
	}
	if len(rpc.Result.Content) == 0 {
		t.Fatalf("%s: no content in %s", name, raw)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(rpc.Result.Content[0].Text), &env); err != nil {
		t.Fatalf("%s: decode envelope %q: %v", name, rpc.Result.Content[0].Text, err)
	}
	return env
}

func dataOf(t *testing.T, env map[string]any) map[string]any {
	t.Helper()
	if env["ok"] != true {
		t.Fatalf("tool failed: %v", env)
	}
	data, _ := env["data"].(map[string]any)
	return data
}

// requireNoLeftovers asserts that no profile directory remains under root and
// that no process still mentions it.
func requireNoLeftovers(t *testing.T, root string, pids ...int) {
	t.Helper()
	for _, pid := range pids {
		dead := time.After(10 * time.Second)
		tick := time.NewTicker(25 * time.Millisecond)
		for isProcessAlive(pid) {
			select {
			case <-dead:
				t.Errorf("browser process %d is still running", pid)
				tick.Stop()
				return
			case <-tick.C:
			}
		}
		tick.Stop()
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("profile root %s is not empty: %v", root, names)
	}
}

// TestManagedBrowserThroughMCP drives the whole feature as an agent with only
// MCP access would: open a headless browser, inspect it, take a screenshot,
// hit the session cap, close it, and check that nothing is left behind. It
// needs an installed Chrome, Chromium or Edge and skips without one.
func TestManagedBrowserThroughMCP(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	ss := startDevServer(t, 1)
	lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "browser-test", "reason": "test", "ttlSec": 120}))
	leaseID, _ := lease["leaseId"].(string)
	if leaseID == "" {
		t.Fatalf("no leaseId in %v", lease)
	}

	open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{
		"leaseId":     leaseID,
		"url":         "/",
		"viewport":    map[string]any{"width": 800, "height": 600},
		"colorScheme": "dark",
	}))
	sid, _ := open["sessionId"].(string)
	pid := int(open["pid"].(float64))
	if sid == "" || pid <= 0 {
		t.Fatalf("fw_browser_open returned %v, want a sessionId and a pid", open)
	}
	t.Logf("opened %v", open)

	// The session is the same one the manual-tab tools see.
	sessions := dataOf(t, ss.tool(t, "fw_session_list", map[string]any{}))["sessions"].([]any)
	if len(sessions) != 1 || sessions[0].(map[string]any)["id"] != sid {
		t.Fatalf("fw_session_list = %v, want exactly session %s", sessions, sid)
	}
	list := dataOf(t, ss.tool(t, "fw_browser_list", map[string]any{}))["browsers"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["sessionId"] != sid {
		t.Fatalf("fw_browser_list = %v, want exactly session %s", list, sid)
	}

	// fw_inspect and fw_snapshot talk to the page through the agent hub.
	inspect := dataOf(t, ss.tool(t, "fw_inspect", map[string]any{"sessionId": sid}))
	if inspect["sessionId"] != sid {
		t.Errorf("fw_inspect sessionId = %v, want %s", inspect["sessionId"], sid)
	}
	plain := dataOf(t, ss.tool(t, "fw_snapshot", map[string]any{"sessionId": sid}))
	if _, has := plain["screenshot"]; has {
		t.Errorf("fw_snapshot without includeScreenshot returned a screenshot")
	}
	snap := dataOf(t, ss.tool(t, "fw_snapshot", map[string]any{"sessionId": sid, "includeScreenshot": true}))
	shot, _ := snap["screenshot"].(string)
	png, err := base64.StdEncoding.DecodeString(shot)
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("fw_snapshot screenshot is not a base64 PNG (%d bytes decoded, err %v)", len(png), err)
	}

	// The internal API exposes the page's protocol session for other features.
	mb, ok := ss.srv.Browsers().BySession(sid)
	if !ok {
		t.Fatalf("BySession(%s) found nothing", sid)
	}
	ev, err := mb.CDP().Evaluate(context.Background(), "innerWidth + 'x' + innerHeight + ' ' + matchMedia('(prefers-color-scheme: dark)').matches", false)
	if err != nil || string(ev.Value) != `"800x600 true"` {
		t.Errorf("CDP().Evaluate got %s, %v; want the emulated viewport and color scheme", ev.Value, err)
	}
	if mb.Info().PID != pid || mb.SessionID() != sid || mb.Browser().PID() != pid {
		t.Errorf("ManagedBrowser accessors disagree with fw_browser_open: %+v", mb.Info())
	}

	// A tab a person opened has no protocol connection: asking for pixels is a coded error.
	ss.srv.Hub().RegisterSession(mcpserver.SessionInfo{ID: "manual-tab"})
	manual := ss.tool(t, "fw_snapshot", map[string]any{"sessionId": "manual-tab", "includeScreenshot": true})
	if manual["ok"] != false || manual["code"] != "FW-BROWSER-NOT-MANAGED" {
		t.Errorf("screenshot of a manual tab = %v, want FW-BROWSER-NOT-MANAGED", manual)
	}

	// The cap: dev.maxBrowsers is 1 here.
	over := ss.tool(t, "fw_browser_open", map[string]any{"leaseId": leaseID})
	if over["ok"] != false || over["code"] != "FW-BROWSER-LIMIT" {
		t.Errorf("second open = %v, want FW-BROWSER-LIMIT", over)
	}
	foreign := ss.tool(t, "fw_browser_open", map[string]any{"leaseId": leaseID, "url": "http://example.com/"})
	if foreign["ok"] != false || foreign["code"] == "" {
		t.Errorf("open of a foreign origin = %v, want a coded refusal", foreign)
	}

	// The stdio bridge reaches the same tools through RemoteHub, which takes its
	// own write lease, so give ours back first.
	dataOf(t, ss.tool(t, "fw_lease_release", map[string]any{"leaseId": leaseID}))
	remote := mcpserver.NewRemoteHub(ss.dir)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	infos, err := remote.ListBrowsers(ctx)
	if err != nil || len(infos) != 1 || infos[0].SessionID != sid {
		t.Fatalf("RemoteHub.ListBrowsers got %+v, %v", infos, err)
	}
	if rs, err := remote.Snapshot(ctx, sid, true); err != nil || rs.Screenshot == "" {
		t.Errorf("RemoteHub.Snapshot got screenshot %d bytes, %v", len(rs.Screenshot), err)
	}
	if ri, err := remote.Inspect(ctx, sid); err != nil || ri.SessionID != sid {
		t.Errorf("RemoteHub.Inspect got %+v, %v", ri, err)
	}
	_, err = remote.OpenBrowser(ctx, mcpserver.BrowserOpenRequest{})
	var coded interface{ FWCode() string }
	if err == nil || !errors.As(err, &coded) || coded.FWCode() != "FW-BROWSER-LIMIT" {
		t.Errorf("RemoteHub.OpenBrowser over the cap got %v, want FW-BROWSER-LIMIT", err)
	}
	if err := remote.CloseBrowser(ctx, sid); err != nil {
		t.Fatalf("RemoteHub.CloseBrowser: %v", err)
	}
	requireNoLeftovers(t, ss.root, pid)
	if left, err := remote.ListBrowsers(ctx); err != nil || len(left) != 0 {
		t.Errorf("RemoteHub.ListBrowsers after close got %+v, %v; want none", left, err)
	}
	if err := remote.CloseBrowser(ctx, sid); err == nil || !errors.As(err, &coded) || coded.FWCode() != "FW-BROWSER-UNKNOWN" {
		t.Errorf("closing twice got %v, want FW-BROWSER-UNKNOWN", err)
	}
	if snap := ss.tool(t, "fw_inspect", map[string]any{"sessionId": sid}); snap["ok"] != false {
		t.Errorf("fw_inspect on the closed session = %v, want a failure", snap)
	}

	// The MCP close path, with a fresh lease.
	lease = dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "browser-test", "reason": "test", "ttlSec": 120}))
	leaseID, _ = lease["leaseId"].(string)
	again := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": leaseID}))
	closed := dataOf(t, ss.tool(t, "fw_browser_close", map[string]any{"leaseId": leaseID, "sessionId": again["sessionId"]}))
	if closed["closed"] != true {
		t.Errorf("fw_browser_close = %v", closed)
	}
	requireNoLeftovers(t, ss.root, int(again["pid"].(float64)))

	// Shutting the dev server down stops a browser that is still open.
	reopened := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": leaseID}))
	pid2 := int(reopened["pid"].(float64))
	ss.stop(t)
	requireNoLeftovers(t, ss.root, pid2)
	if strings.Contains(strings.Join(listRoot(ss.root), ","), "p-") {
		t.Errorf("profiles left after shutdown: %v", listRoot(ss.root))
	}
}

func listRoot(root string) []string {
	entries, _ := os.ReadDir(root)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}
