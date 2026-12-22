package devserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

func TestDevServerStrictCSPAndAssets(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; connect-src 'self'")
		_, _ = io.WriteString(w, `<!doctype html><html><head><title>App</title></head><body><div id="app"></div></body></html>`)
	}))
	defer upstream.Close()

	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{
		ProjectDir:   t.TempDir(),
		Config:       cfg,
		UpstreamAddr: upstream.URL,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if len(srv.MCPToken()) != 64 || len(srv.BrowserSessionToken()) != 64 {
		t.Fatalf("expected 64-char hex 256-bit tokens, got mcp=%d browser=%d", len(srv.MCPToken()), len(srv.BrowserSessionToken()))
	}
	if srv.MCPToken() == srv.BrowserSessionToken() {
		t.Fatal("mcpToken and browserSessionToken must be distinct")
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	body := string(bodyBytes)

	if !strings.Contains(body, `<meta name="fw-dev" content="1">`) {
		t.Errorf("missing fw-dev meta tag in %q", body)
	}
	if !strings.Contains(body, `<meta name="fw-dev-session" content="`+srv.BrowserSessionToken()+`">`) {
		t.Errorf("missing fw-dev-session meta tag in %q", body)
	}
	if strings.Contains(body, srv.MCPToken()) {
		t.Fatal("mcpToken must NEVER be leaked in browser HTML")
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "<style") {
		t.Errorf("strict CSP violation: inline <script> or <style> injected: %q", body)
	}

	csp := resp.Header.Get("Content-Security-Policy")
	if strings.Contains(csp, "'unsafe-inline'") || strings.Contains(csp, "'unsafe-eval'") {
		t.Errorf("dev CSP must not add unsafe-inline or unsafe-eval: %q", csp)
	}
	if !strings.Contains(csp, "ws://") {
		t.Errorf("dev CSP should relax connect-src for ws://: %q", csp)
	}

	// Verify /_fw/dev/client.js and /_fw/dev/overlay.css
	jsResp, err := http.Get(ts.URL + "/_fw/dev/client.js")
	if err != nil {
		t.Fatalf("GET client.js: %v", err)
	}
	jsBytes, _ := io.ReadAll(jsResp.Body)
	jsResp.Body.Close()
	if jsResp.StatusCode != http.StatusOK {
		t.Errorf("client.js status = %d, want 200", jsResp.StatusCode)
	}
	js := string(jsBytes)
	for _, want := range []string{"__FW_HOTSWAP__", "instantiateStreaming", `role", "alertdialog"`, "Copy LLM Debug JSON", "cancelGoTimers(oldGo)", "_scheduledTimeouts"} {
		if !strings.Contains(js, want) {
			t.Errorf("client.js missing %q", want)
		}
	}

	cssResp, err := http.Get(ts.URL + "/_fw/dev/overlay.css")
	if err != nil {
		t.Fatalf("GET overlay.css: %v", err)
	}
	cssResp.Body.Close()
	if cssResp.StatusCode != http.StatusOK {
		t.Errorf("overlay.css status = %d, want 200", cssResp.StatusCode)
	}
}

func TestDevServerLockAndDevJSONLifecycle(t *testing.T) {
	dir := t.TempDir()
	// Write a stale lock with a dead PID.
	fwDir := filepath.Join(dir, ".fw")
	if err := os.MkdirAll(fwDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fwDir, "dev.lock"), []byte(`{"pid":99999999,"port":3000}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: dir, Config: cfg})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start(ctx)
	}()

	devJSONPath := filepath.Join(fwDir, "dev.json")
	var raw []byte
	pollUntil(3*time.Second, 20*time.Millisecond, func() bool {
		raw, err = os.ReadFile(devJSONPath)
		return err == nil
	})
	if err != nil {
		cancel()
		t.Fatalf("dev.json was not created: %v", err)
	}

	var info DevRuntimeInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		cancel()
		t.Fatalf("unmarshal dev.json: %v", err)
	}
	if info.MCPToken != srv.MCPToken() {
		t.Errorf("dev.json token = %q, want %q", info.MCPToken, srv.MCPToken())
	}

	// Attempting a second lock with current PID's active lock should conflict if another PID,
	// or succeed for same PID; test conflict by writing a live PID (our own PID) and calling acquireLock with pid+1.
	if _, lockErr := acquireLock(dir, os.Getpid()+1, info.Port); !errors.Is(lockErr, ErrPortOrLockConflict) {
		t.Errorf("expected ErrPortOrLockConflict for active PID, got %v", lockErr)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Start exit err: %v", err)
	}
	if _, err := os.Stat(devJSONPath); !os.IsNotExist(err) {
		t.Errorf("dev.json should be unlinked on shutdown")
	}
}

func TestAgentHubOperations(t *testing.T) {
	hub := NewAgentHub("tok123", "127.0.0.1:3000", 3000, 1234)
	hub.RegisterSession(mcpserver.SessionInfo{
		ID:          "tab-1",
		Predecessor: "tab-0",
		URL:         "http://127.0.0.1:3000/",
	})
	hub.UpdateSessionSnapshot(
		"tab-1",
		[]mcpserver.SignalSnapshot{{Key: "count", TypeTag: "int", Value: 42}},
		&mcpserver.OwnerNode{ID: "root", Name: "App", Signals: []string{"count"}},
		[]mcpserver.CausalEvent{{Kind: "signal:set", Target: "count", Detail: "42"}},
		&mcpserver.CrashReport{SessionID: "tab-1", Code: "FW-RX-CYCLE", Message: "cycle", Stack: diag.StackBuckets{}},
	)

	if len(hub.Sessions()) != 1 {
		t.Fatalf("got %d sessions, want 1", len(hub.Sessions()))
	}
	sig, err := hub.GetSignal("tab-1", "count")
	if err != nil || sig.Value != 42 {
		t.Fatalf("GetSignal = (%+v, %v), want 42", sig, err)
	}
	updated, err := hub.SetSignal(context.Background(), "tab-1", "count", 99)
	if err != nil || updated.Value != 99 {
		t.Fatalf("SetSignal = (%+v, %v), want 99", updated, err)
	}
	if err := hub.Navigate(context.Background(), "tab-1", "/about"); err != nil {
		t.Fatalf("Navigate: %v", err)
	}
	if err := hub.Reload(context.Background(), "tab-1", false); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	trace, err := hub.CausalTrace("tab-1")
	if err != nil || len(trace) != 1 {
		t.Fatalf("CausalTrace = (%+v, %v)", trace, err)
	}
	crash, err := hub.CrashReport("tab-1")
	if err != nil || crash == nil || crash.Code != "FW-RX-CYCLE" {
		t.Fatalf("CrashReport = (%+v, %v)", crash, err)
	}
}

func TestDevServerDNSRebindingAndOriginProtection(t *testing.T) {
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{
		ProjectDir: t.TempDir(),
		Config:     cfg,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	handler := srv.Handler()

	// Non-loopback Host header must receive 403 Forbidden across all endpoints.
	for _, path := range []string{
		"/",
		"/_fw/dev/events?token=" + srv.BrowserSessionToken(),
		"/_fw/agent-ws",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "evil.com:3000"
		if path == "/_fw/agent-ws" {
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with Host=evil.com:3000: status = %d, want 403", path, rec.Code)
		}
	}

	// Cross-origin Origin header must receive 403 Forbidden on SSE and WebSocket.
	for _, tc := range []struct {
		name   string
		path   string
		host   string
		origin string
		ws     bool
	}{
		{
			name:   "SSE evil origin",
			path:   "/_fw/dev/events?token=" + srv.BrowserSessionToken(),
			host:   "127.0.0.1:3000",
			origin: "https://evil.com",
		},
		{
			name:   "SSE cross-port loopback origin",
			path:   "/_fw/dev/events?token=" + srv.BrowserSessionToken(),
			host:   "127.0.0.1:3000",
			origin: "http://127.0.0.1:9999",
		},
		{
			name:   "WS evil origin",
			path:   "/_fw/agent-ws",
			host:   "localhost:3000",
			origin: "https://evil.com",
			ws:     true,
		},
		{
			name:   "WS cross-host loopback origin",
			path:   "/_fw/agent-ws",
			host:   "localhost:3000",
			origin: "http://127.0.0.1:3000",
			ws:     true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Host = tc.host
			req.Header.Set("Origin", tc.origin)
			if tc.ws {
				req.Header.Set("Upgrade", "websocket")
				req.Header.Set("Connection", "Upgrade")
				req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403 (body=%s)", rec.Code, rec.Body.String())
			}
		})
	}

	// Same-origin loopback Origin passes Origin check (SSE fails auth only if wrong token, passes if valid token).
	req := httptest.NewRequest(http.MethodGet, "/_fw/dev/events?token=wrong", nil)
	req.Host = "127.0.0.1:3000"
	req.Header.Set("Origin", "http://127.0.0.1:3000")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("same-origin SSE with bad token: status = %d, want 401 (origin check should pass)", rec.Code)
	}
}

func TestDevServerAssetsMimePrecompressedAndFallbackShell(t *testing.T) {
	dir := t.TempDir()
	// The dev server serves its own build from .fw/dev, not the release dist (#174).
	distDir := filepath.Join(dir, ".fw", "dev")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.deadbeef.wasm"), []byte("raw-wasm"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.deadbeef.wasm.br"), []byte("br-wasm"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "wasm_exec.111111.js"), []byte("console.log('wasm_exec')"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "loader.222222.js"), []byte("console.log('loader')"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "app.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := config.EmitManifest(distDir, config.Manifest{
		SchemaVersion: config.SchemaVersionV1,
		BuildHash:     "deadbeef",
		Assets: config.ManifestAssets{
			Wasm:     "app.deadbeef.wasm",
			WasmExec: "wasm_exec.111111.js",
			Loader:   "loader.222222.js",
		},
	}); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{ProjectDir: dir, Config: cfg})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h := srv.Handler()

	// 1. /_fw/assets/<wasm> must return application/wasm (not text/html).
	req := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.deadbeef.wasm", nil)
	req.Host = "127.0.0.1:3000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET wasm status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/wasm" {
		t.Fatalf("wasm Content-Type = %q, want application/wasm", ct)
	}
	if rec.Body.String() != "raw-wasm" {
		t.Fatalf("wasm body = %q, want raw-wasm", rec.Body.String())
	}

	// 2. Accept-Encoding: br negotiates precompressed .br with application/wasm.
	reqBr := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.deadbeef.wasm", nil)
	reqBr.Host = "127.0.0.1:3000"
	reqBr.Header.Set("Accept-Encoding", "gzip, br")
	recBr := httptest.NewRecorder()
	h.ServeHTTP(recBr, reqBr)
	if recBr.Code != http.StatusOK || recBr.Header().Get("Content-Encoding") != "br" || recBr.Header().Get("Content-Type") != "application/wasm" {
		t.Fatalf("br negotiation failed: code=%d enc=%q ct=%q", recBr.Code, recBr.Header().Get("Content-Encoding"), recBr.Header().Get("Content-Type"))
	}

	// 3. /_fw/assets/wasm_exec.js aliases manifest wasmExec and /_fw/assets/app.css returns text/css.
	reqAlias := httptest.NewRequest(http.MethodGet, "/_fw/assets/wasm_exec.js", nil)
	reqAlias.Host = "127.0.0.1:3000"
	recAlias := httptest.NewRecorder()
	h.ServeHTTP(recAlias, reqAlias)
	if recAlias.Code != http.StatusOK || !strings.Contains(recAlias.Header().Get("Content-Type"), "application/javascript") {
		t.Fatalf("wasm_exec.js alias failed: code=%d ct=%q", recAlias.Code, recAlias.Header().Get("Content-Type"))
	}

	reqCSS := httptest.NewRequest(http.MethodGet, "/_fw/assets/app.css", nil)
	reqCSS.Host = "127.0.0.1:3000"
	recCSS := httptest.NewRecorder()
	h.ServeHTTP(recCSS, reqCSS)
	if recCSS.Code != http.StatusOK || !strings.Contains(recCSS.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("app.css failed: code=%d ct=%q", recCSS.Code, recCSS.Header().Get("Content-Type"))
	}

	// 4. Missing asset returns 404, not HTML shell.
	reqMissing := httptest.NewRequest(http.MethodGet, "/_fw/assets/nope.wasm", nil)
	reqMissing.Host = "127.0.0.1:3000"
	recMissing := httptest.NewRecorder()
	h.ServeHTTP(recMissing, reqMissing)
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d, want 404", recMissing.Code)
	}

	// 5. Fallback shell includes manifest wasm_exec, loader, wasm preload, and /_fw/dev/client.js.
	reqShell := httptest.NewRequest(http.MethodGet, "/", nil)
	reqShell.Host = "127.0.0.1:3000"
	recShell := httptest.NewRecorder()
	h.ServeHTTP(recShell, reqShell)
	if recShell.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", recShell.Code)
	}
	shell := recShell.Body.String()
	for _, want := range []string{
		"/_fw/assets/wasm_exec.111111.js",
		"/_fw/assets/loader.222222.js",
		"/_fw/assets/app.deadbeef.wasm",
		"/_fw/dev/client.js",
	} {
		if !strings.Contains(shell, want) {
			t.Errorf("fallback shell missing %q:\n%s", want, shell)
		}
	}

	// Without a build, the page names no build asset (none exists yet) and loads
	// the dev client, which connects the page to fw dev.
	_ = os.Remove(filepath.Join(distDir, "fw-manifest.json"))
	recShellNoManifest := httptest.NewRecorder()
	h.ServeHTTP(recShellNoManifest, reqShell)
	noManifestShell := recShellNoManifest.Body.String()
	for _, banned := range []string{"/_fw/assets/wasm_exec.js", "/_fw/assets/loader.js"} {
		if strings.Contains(noManifestShell, banned) {
			t.Errorf("fallback shell (no manifest) names %q, which does not exist before the build:\n%s", banned, noManifestShell)
		}
	}
	if !strings.Contains(noManifestShell, "/_fw/dev/client.js") {
		t.Errorf("fallback shell (no manifest) does not load the dev client:\n%s", noManifestShell)
	}
}

func TestDevServerInitialBuildAndMCPOnMutateRebuild(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Dev.Addr = "127.0.0.1:0"
	cfg.Dev.DebounceMs = 20
	if err := config.Save(filepath.Join(dir, "fw.json"), cfg); err != nil {
		t.Fatal(err)
	}

	var builds atomic.Int32
	buildDoneCh := make(chan string, 8)
	srv, err := New(Options{
		ProjectDir: dir,
		Config:     cfg,
		BuildFunc: func(ctx context.Context) (builder.BuildResult, error) {
			n := builds.Add(1)
			return builder.BuildResult{
				BuildHash: "hash-" + string(rune('0'+n)),
				WasmFile:  "app.wasm",
			}, nil
		},
		OnEvent: func(ev Event) {
			if ev.Type == "build-ok" {
				select {
				case buildDoneCh <- ev.BuildHash:
				default:
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start(ctx)
	}()

	// 1. Initial startup build runs automatically without any file edit.
	select {
	case h := <-buildDoneCh:
		if h == "" {
			t.Fatal("expected non-empty buildHash on initial build")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial startup build")
	}
	if builds.Load() != 1 {
		t.Fatalf("initial build count = %d, want 1", builds.Load())
	}

	// 2. MCP mutation via HTTP /_fw/mcp triggers OnMutate -> coalesced rebuild (NOT suppressed!).
	// Wait for dev.json so we know server is listening.
	var devInfo DevRuntimeInfo
	pollUntil(3*time.Second, 10*time.Millisecond, func() bool {
		raw, rerr := os.ReadFile(filepath.Join(dir, ".fw", "dev.json"))
		return rerr == nil && json.Unmarshal(raw, &devInfo) == nil && devInfo.Addr != ""
	})
	if devInfo.Addr == "" {
		t.Fatal("dev.json not ready")
	}

	callMCP := func(id int, method string, params any) map[string]any {
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		})
		req, _ := http.NewRequest(http.MethodPost, "http://"+devInfo.Addr+"/_fw/mcp", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+srv.MCPToken())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("MCP %s failed: %v", method, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode MCP response: %v", err)
		}
		return out
	}

	leaseResp := callMCP(1, "tools/call", map[string]any{
		"name":      "fw_lease_acquire",
		"arguments": map[string]any{"holder": "test"},
	})
	leaseRes := leaseResp["result"].(map[string]any)
	leaseText := leaseRes["content"].([]any)[0].(map[string]any)["text"].(string)
	var leaseEnv map[string]any
	_ = json.Unmarshal([]byte(leaseText), &leaseEnv)
	leaseID := leaseEnv["data"].(map[string]any)["leaseId"].(string)

	// Perform two rapid mutating MCP calls; they should coalesce into a single rebuild.
	callMCP(2, "tools/call", map[string]any{
		"name":      "fw_feature_enable",
		"arguments": map[string]any{"leaseId": leaseID, "feature": "pwa"},
	})
	callMCP(3, "tools/call", map[string]any{
		"name":      "fw_feature_disable",
		"arguments": map[string]any{"leaseId": leaseID, "feature": "pwa"},
	})

	select {
	case <-buildDoneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for MCP OnMutate rebuild")
	}
	// A settle window verifies the two rapid edits coalesced into 1 rebuild (total 2):
	// a stray third build would show up as soon as it starts.
	if !holdsFor(100*time.Millisecond, 5*time.Millisecond, func() bool { return builds.Load() == 2 }) {
		t.Fatalf("builds after coalesced MCP edits = %d, want 2 (1 startup + 1 coalesced)", builds.Load())
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Start exit err: %v", err)
	}
}

func TestWatchCoordinatorMultiRebuild(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "main.go")
	if err := os.WriteFile(target, []byte("package main\n// v0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rebuilds := make(chan int, 16)
	var count atomic.Int32
	wc := newWatchCoordinator(dir, 25, func(ctx context.Context) {
		rebuilds <- int(count.Add(1))
	})

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- wc.Run(ctx)
	}()
	// Edits made before the watcher registers rootDir are never seen.
	select {
	case <-wc.ready:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("watcher never registered its directories")
	}

	for i := 1; i <= 3; i++ {
		if err := os.WriteFile(target, []byte(fmt.Sprintf("package main\n// v%d\n", i)), 0o644); err != nil {
			cancel()
			t.Fatal(err)
		}
		select {
		case got := <-rebuilds:
			if got != i {
				cancel()
				t.Fatalf("rebuild #%d got count %d", i, got)
			}
		case <-time.After(3 * time.Second):
			cancel()
			t.Fatalf("timed out waiting for file-triggered rebuild #%d (timerCh not reset?)", i)
		}
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("watchCoordinator.Run exit err: %v", err)
	}
}

func writeMaskedClientWSFrame(w io.Writer, opcode byte, payload []byte) error {
	var hdr []byte
	hdr = append(hdr, 0x80|opcode)
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 65535:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		hdr = append(hdr, 0x80|127)
		hdr = append(hdr, ext[:]...)
	}
	mask := [4]byte{0x12, 0x34, 0x56, 0x78}
	hdr = append(hdr, mask[:]...)
	masked := make([]byte, n)
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	if n > 0 {
		_, err := w.Write(masked)
		return err
	}
	return nil
}

func dialAgentWS(t *testing.T, addr, token, sessionID string) (net.Conn, *bufio.Reader) {
	t.Helper()
	return dialAgentWSState(t, addr, token, sessionID, "")
}

// dialAgentWSState dials as a page declaring state in its auth frame; "rpc"
// means the page answers state RPCs.
func dialAgentWSState(t *testing.T, addr, token, sessionID, state string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	req := "GET /_fw/agent-ws HTTP/1.1\r\n" +
		"Host: " + addr + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		conn.Close()
		t.Fatalf("write upgrade: %v", err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101") {
		conn.Close()
		t.Fatalf("unexpected upgrade status %q (err=%v)", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			conn.Close()
			t.Fatalf("read upgrade headers: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}
	authPayload, _ := json.Marshal(map[string]any{
		"type":      "auth",
		"token":     token,
		"sessionId": sessionID,
		"url":       "/",
		"state":     state,
	})
	if err := writeMaskedClientWSFrame(conn, 0x1, authPayload); err != nil {
		conn.Close()
		t.Fatalf("write auth frame: %v", err)
	}
	return conn, br
}

func TestAgentHubWSConcurrentWritesAndDisconnectCleanup(t *testing.T) {
	hub := NewAgentHub("ws-tok", "127.0.0.1:0", 0, os.Getpid())
	ts := httptest.NewServer(http.HandlerFunc(hub.HandleAgentWS))
	defer ts.Close()
	addr := ts.Listener.Addr().String()

	conn, br := dialAgentWS(t, addr, "ws-tok", "tab-race")
	if !pollUntil(2*time.Second, 5*time.Millisecond, func() bool { return len(hub.Sessions()) > 0 }) {
		conn.Close()
		t.Fatal("timed out waiting for WS session registration")
	}

	const pingCount = 40
	const msgCount = 40

	var writeWG sync.WaitGroup
	writeWG.Add(2)
	go func() {
		defer writeWG.Done()
		for i := 0; i < pingCount; i++ {
			payload := []byte(fmt.Sprintf("ping-%02d-%s", i, strings.Repeat("x", 128)))
			if err := writeMaskedClientWSFrame(conn, 0x9, payload); err != nil {
				return
			}
		}
	}()
	go func() {
		defer writeWG.Done()
		for i := 0; i < msgCount; i++ {
			_, _ = hub.SetSignal(context.Background(), "tab-race", "counter", fmt.Sprintf("val-%02d-%s", i, strings.Repeat("y", 128)))
		}
	}()

	pongs := 0
	texts := 0
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for pongs < pingCount {
		op, payload, err := readWSFrame(br)
		if err != nil {
			t.Fatalf("readWSFrame failed after %d pongs, %d texts: %v", pongs, texts, err)
		}
		switch op {
		case 0xA:
			if !strings.HasPrefix(string(payload), "ping-") {
				t.Fatalf("corrupted pong payload: %q", string(payload))
			}
			pongs++
		case 0x1:
			var m map[string]any
			if err := json.Unmarshal(payload, &m); err != nil {
				t.Fatalf("corrupted text frame JSON: %v (raw=%q)", err, string(payload))
			}
			texts++
		default:
			t.Fatalf("unexpected opcode 0x%x", op)
		}
	}
	writeWG.Wait()

	// Closing the connection must clean up h.sessions["tab-race"].
	_ = conn.Close()
	if !pollUntil(2*time.Second, 5*time.Millisecond, func() bool { return len(hub.Sessions()) == 0 }) {
		t.Fatalf("expected disconnected session cleanup, still have %+v", hub.Sessions())
	}
	if _, err := hub.Signals(""); err == nil || !strings.Contains(err.Error(), "no active browser sessions") {
		t.Fatalf("expected no active browser sessions error after disconnect, got %v", err)
	}

	// Reconnecting with the same sessionId must NOT be deleted when the older connection closes.
	conn1, _ := dialAgentWS(t, addr, "ws-tok", "tab-reuse")
	if !pollUntil(2*time.Second, 5*time.Millisecond, func() bool { return len(hub.Sessions()) > 0 }) {
		conn1.Close()
		t.Fatal("timed out waiting for conn1")
	}
	conn2, _ := dialAgentWS(t, addr, "ws-tok", "tab-reuse")
	// Send a snapshot from conn2 so we know conn2 completed registration and replaced st.conn.
	snap, _ := json.Marshal(map[string]any{
		"type":    "snapshot",
		"signals": []mcpserver.SignalSnapshot{{Key: "from", Value: "conn2"}},
	})
	if err := writeMaskedClientWSFrame(conn2, 0x1, snap); err != nil {
		conn1.Close()
		conn2.Close()
		t.Fatal(err)
	}
	if !pollUntil(2*time.Second, 5*time.Millisecond, func() bool {
		sig, err := hub.GetSignal("tab-reuse", "from")
		return err == nil && sig.Value == "conn2"
	}) {
		conn1.Close()
		conn2.Close()
		t.Fatal("timed out waiting for conn2 snapshot")
	}

	_ = conn1.Close()
	// Closing the replaced conn1 has no observable completion, so the session
	// must stay registered for a short window; a wrong cleanup shows up at once.
	if !holdsFor(50*time.Millisecond, 5*time.Millisecond, func() bool { return len(hub.Sessions()) == 1 }) {
		conn2.Close()
		t.Fatalf("closing replaced conn1 deleted active conn2 session: %+v", hub.Sessions())
	}
	_ = conn2.Close()
	if !pollUntil(2*time.Second, 5*time.Millisecond, func() bool { return len(hub.Sessions()) == 0 }) {
		t.Fatalf("expected session cleanup after conn2 close, got %+v", hub.Sessions())
	}
}
