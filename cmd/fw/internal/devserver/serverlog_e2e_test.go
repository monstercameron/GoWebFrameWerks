package devserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// serverPanicsAtInit is an app server whose package initialization panics, the
// way a CSS escape in a package-level css.Global rule does (issue #161). The
// dev server must show the panic in the page and through fw_server_log.
const serverPanicsAtInit = `package main

import (
	"net/http"
	"os"
)

var probe = func() int { panic("FW-SEC-RAW-CSS-ESCAPE: probe panics at init") }()

func main() {
	_ = probe
	_ = http.ListenAndServe(os.Getenv("ADDR"), http.NotFoundHandler())
}
`

// serverPanicsAfterUp serves "/" and, on "/crash", panics in a goroutine, which
// ends the process. The dev server must report that panic through fw_server_log.
const serverPanicsAfterUp = `package main

import (
	"net/http"
	"os"
)

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/crash", func(w http.ResponseWriter, _ *http.Request) {
		go func() { panic("FW-SEC-TEST: boom after start") }()
		_, _ = w.Write([]byte("crashing"))
	})
	_ = http.ListenAndServe(os.Getenv("ADDR"), mux)
}
`

// serverE2ETimeout bounds each wait. The first start of an app server builds it
// with the go tool, which is slow on a loaded machine.
const serverE2ETimeout = 4 * time.Minute

// startServerProject writes a module whose ./server package is serverMain and
// starts a dev server for it with a stub build, so only the app server is real.
func startServerProject(t *testing.T, serverMain string) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"go.mod":         "module servererrapp\n\ngo 1.25.0\n",
		"server/main.go": serverMain,
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.App.ServerPkg = "./server"
	cfg.Dev.Addr = "127.0.0.1:0"
	srv, err := New(Options{
		ProjectDir: dir,
		Config:     cfg,
		BuildFunc: func(context.Context) (builder.BuildResult, error) {
			return builder.BuildResult{BuildHash: "servererr"}, nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-errCh:
		case <-time.After(time.Minute):
			t.Error("dev server did not stop")
		}
	})

	var info DevRuntimeInfo
	if !pollUntil(serverE2ETimeout, 10*time.Millisecond, func() bool {
		raw, err := os.ReadFile(filepath.Join(dir, ".fw", "dev.json"))
		return err == nil && json.Unmarshal(raw, &info) == nil && info.Addr != ""
	}) {
		t.Fatal("dev.json was never written")
	}
	return srv, info.Addr
}

// serverLogTool calls fw_server_log over the dev server's MCP endpoint.
func serverLogTool(t *testing.T, srv *Server, addr string, lines int) mcpserver.ServerLogData {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": "fw_server_log", "arguments": map[string]any{"lines": lines}},
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/_fw/mcp", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+srv.MCPToken())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("fw_server_log: %v", err)
	}
	defer resp.Body.Close()
	var rpc struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
		t.Fatalf("decode fw_server_log: %v", err)
	}
	if rpc.Result.IsError || len(rpc.Result.Content) == 0 {
		t.Fatalf("fw_server_log failed: %+v", rpc.Result)
	}
	var env struct {
		OK   bool                    `json:"ok"`
		Data mcpserver.ServerLogData `json:"data"`
	}
	if err := json.Unmarshal([]byte(rpc.Result.Content[0].Text), &env); err != nil || !env.OK {
		t.Fatalf("fw_server_log envelope %q: %v", rpc.Result.Content[0].Text, err)
	}
	return env.Data
}

// getPage fetches path from the dev server and returns the status and body.
func getPage(t *testing.T, addr, path string) (int, string) {
	t.Helper()
	return fetch(t, addr, path, "")
}

// getDocument fetches path the way a browser navigation does, which is what the
// dev server answers with its startup failure page.
func getDocument(t *testing.T, addr, path string) (int, string) {
	t.Helper()
	return fetch(t, addr, path, "text/html")
}

func fetch(t *testing.T, addr, path, accept string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// TestDevShowsServerPanicAtStartupInPageAndTool is the #161 repro end to end: an
// app server that panics while it initializes, under the dev server. The page
// answers with the failure, and fw_server_log returns the panic.
func TestDevShowsServerPanicAtStartupInPageAndTool(t *testing.T) {
	srv, addr := startServerProject(t, serverPanicsAtInit)
	const panicText = "FW-SEC-RAW-CSS-ESCAPE: probe panics at init"

	var data mcpserver.ServerLogData
	if !pollUntil(serverE2ETimeout, 200*time.Millisecond, func() bool {
		data = serverLogTool(t, srv, addr, 200)
		return data.StartupFailure != ""
	}) {
		t.Fatalf("fw_server_log never reported a startup failure; last data %+v", data)
	}
	if !strings.Contains(data.Panic, "panic: "+panicText) {
		t.Errorf("fw_server_log panic = %q, want the init panic", data.Panic)
	}
	if !strings.Contains(data.StartupFailure, "exited during startup") || !strings.Contains(data.StartupFailure, panicText) {
		t.Errorf("startupFailure = %q, want the exit and the panic", data.StartupFailure)
	}

	status, body := getDocument(t, addr, "/")
	if status != http.StatusInternalServerError {
		t.Fatalf("GET / status = %d, want 500 with the failure", status)
	}
	if !strings.Contains(body, "panic: "+panicText) {
		t.Errorf("GET / body does not show the init panic:\n%s", body)
	}
}

// TestDevReportsServerPanicAfterStart covers a server that panics after it was
// up: its output, including the panic, is returned by fw_server_log.
func TestDevReportsServerPanicAfterStart(t *testing.T) {
	srv, addr := startServerProject(t, serverPanicsAfterUp)

	if !pollUntil(serverE2ETimeout, 200*time.Millisecond, func() bool {
		status, body := getPage(t, addr, "/")
		return status == http.StatusOK && body == "ok"
	}) {
		t.Fatal("the app server never answered /")
	}
	// The response is cut off when the process dies, so its error is expected.
	_, _ = getPage(t, addr, "/crash")

	const panicText = "FW-SEC-TEST: boom after start"
	var data mcpserver.ServerLogData
	if !pollUntil(serverE2ETimeout, 200*time.Millisecond, func() bool {
		data = serverLogTool(t, srv, addr, 200)
		return strings.Contains(data.Panic, panicText)
	}) {
		t.Fatalf("fw_server_log never returned the panic; last data %+v", data)
	}
	if data.StartupFailure != "" {
		t.Errorf("startupFailure = %q for a server that started, want empty", data.StartupFailure)
	}
}
