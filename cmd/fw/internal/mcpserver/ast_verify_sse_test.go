package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeTempGoModule(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	goMod := "module example.com/fwtest\n\ngo 1.22\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	for rel, content := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	return dir
}

func TestVerifyDualTargetGoFile(t *testing.T) {
	const origPortable = "package app\n\nfunc Greet(name string) string {\n\treturn \"hi \" + name\n}\n"
	const origWasm = "//go:build js && wasm\n\npackage app\n\nfunc PlatformTag() string {\n\treturn \"wasm\"\n}\n"

	tests := []struct {
		name       string
		relPath    string
		newSource  string
		wantErr    bool
		wantTarget string
	}{
		{
			name:      "valid dual-target edit passes native and js/wasm without touching disk",
			relPath:   "app/app.go",
			newSource: "package app\n\nfunc Greet(name string) string {\n\treturn \"hello, \" + name\n}\n",
			wantErr:   false,
		},
		{
			name:       "syntax error fails fast with FW-MCP-AST-VERIFY",
			relPath:    "app/app.go",
			newSource:  "package app\n\nfunc Greet(\n",
			wantErr:    true,
			wantTarget: "syntax",
		},
		{
			name:       "broken type edit fails with FW-MCP-AST-VERIFY and leaves disk untouched",
			relPath:    "app/app.go",
			newSource:  "package app\n\nfunc Greet(name string) string {\n\tvar bad int = name\n\t_ = bad\n\treturn name\n}\n",
			wantErr:    true,
			wantTarget: "native",
		},
		{
			name:       "wasm-only type error fails js/wasm target with FW-MCP-AST-VERIFY",
			relPath:    "app/app_wasm.go",
			newSource:  "//go:build js && wasm\n\npackage app\n\nfunc PlatformTag() string {\n\tvar bad int = \"wasm\"\n\t_ = bad\n\treturn \"wasm\"\n}\n",
			wantErr:    true,
			wantTarget: "js/wasm",
		},
		{
			name:       "path traversal outside projectDir is rejected",
			relPath:    "../outside.go",
			newSource:  "package app\n",
			wantErr:    true,
			wantTarget: "path",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			projectDir := writeTempGoModule(t, map[string]string{
				"app/app.go":      origPortable,
				"app/app_wasm.go": origWasm,
			})

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			err := VerifyDualTargetGoFile(ctx, projectDir, tc.relPath, []byte(tc.newSource))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("got nil error, want *ASTVerifyError (%s)", ASTVerifyCode)
				}
				var verifyErr *ASTVerifyError
				if !errors.As(err, &verifyErr) {
					t.Fatalf("got error type %T (%v), want *ASTVerifyError", err, err)
				}
				if verifyErr.Code != ASTVerifyCode {
					t.Errorf("got code %q, want %q", verifyErr.Code, ASTVerifyCode)
				}
				if tc.wantTarget != "" && verifyErr.Target != tc.wantTarget {
					t.Errorf("got target %q, want %q (err=%v)", verifyErr.Target, tc.wantTarget, err)
				}
				if !strings.Contains(err.Error(), ASTVerifyCode) {
					t.Errorf("got error string %q, want substring %q", err.Error(), ASTVerifyCode)
				}
			} else if err != nil {
				t.Fatalf("got unexpected error: %v", err)
			}

			// Verify working-tree files on disk were never modified.
			gotPortable, err := os.ReadFile(filepath.Join(projectDir, "app", "app.go"))
			if err != nil {
				t.Fatalf("read app.go: %v", err)
			}
			if string(gotPortable) != origPortable {
				t.Errorf("app.go modified on disk: got %q, want %q", string(gotPortable), origPortable)
			}
			gotWasm, err := os.ReadFile(filepath.Join(projectDir, "app", "app_wasm.go"))
			if err != nil {
				t.Fatalf("read app_wasm.go: %v", err)
			}
			if string(gotWasm) != origWasm {
				t.Errorf("app_wasm.go modified on disk: got %q, want %q", string(gotWasm), origWasm)
			}
		})
	}
}

func TestVerifyDualTargetGoFileRejectsSymlinkEscape(t *testing.T) {
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.go")
	if err := os.WriteFile(outsideFile, []byte("package outside\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	projectDir := writeTempGoModule(t, map[string]string{
		"app/app.go": "package app\n\nfunc Hello() string { return \"hi\" }\n",
	})

	// Create a directory symlink (or Windows junction fallback) inside projectDir pointing outside.
	linkDir := filepath.Join(projectDir, "app", "linked")
	if err := os.Symlink(outside, linkDir); err != nil {
		if runtime.GOOS != "windows" {
			t.Skipf("os.Symlink unavailable: %v", err)
		}
		if jErr := exec.Command("cmd", "/c", "mklink", "/J", linkDir, outside).Run(); jErr != nil {
			t.Skipf("symlink and junction unavailable: %v / %v", err, jErr)
		}
	}

	// 1. Existing file accessed via symlinked directory must be rejected.
	err := VerifyDualTargetGoFile(context.Background(), projectDir, "app/linked/secret.go", []byte("package outside\n"))
	if err == nil {
		t.Fatal("expected symlink escape to existing outside file to be rejected")
	}
	var verifyErr *ASTVerifyError
	if !errors.As(err, &verifyErr) || verifyErr.Target != "path" {
		t.Fatalf("got err %v, want *ASTVerifyError with target=path", err)
	}

	// 2. Non-existent file inside symlinked directory (ancestor resolution) must also be rejected.
	err = VerifyDualTargetGoFile(context.Background(), projectDir, "app/linked/newfile.go", []byte("package outside\n"))
	if err == nil {
		t.Fatal("expected symlink escape for non-existent file inside linked dir to be rejected")
	}
	if !errors.As(err, &verifyErr) || verifyErr.Target != "path" {
		t.Fatalf("got err %v, want *ASTVerifyError with target=path", err)
	}

	// 3. If file symlinks are supported on this host, verify direct file symlink escape too.
	linkFile := filepath.Join(projectDir, "app", "escape.go")
	if symErr := os.Symlink(outsideFile, linkFile); symErr == nil {
		err = VerifyDualTargetGoFile(context.Background(), projectDir, "app/escape.go", []byte("package outside\n"))
		if err == nil {
			t.Fatal("expected direct file symlink escape to be rejected")
		}
		if !errors.As(err, &verifyErr) || verifyErr.Target != "path" {
			t.Fatalf("got err %v, want *ASTVerifyError with target=path", err)
		}
	}
}

func TestSSEBrokerDeliveryAndDisconnectCleanup(t *testing.T) {
	broker := NewSSEBroker()
	broker.heartbeatInterval = 25 * time.Millisecond

	srv := httptest.NewServer(broker)
	t.Cleanup(srv.Close)

	reqCtx, cancelReq := context.WithCancel(context.Background())
	defer cancelReq()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("GET SSE stream: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
		t.Errorf("got Content-Type %q, want %q", got, "text/event-stream; charset=utf-8")
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("got Cache-Control %q, want %q", got, "no-cache")
	}

	lineCh := make(chan string, 32)
	scanErrCh := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			lineCh <- scanner.Text()
		}
		scanErrCh <- scanner.Err()
		close(lineCh)
	}()

	waitLine := func(pred func(string) bool, desc string) string {
		t.Helper()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for {
			select {
			case line, ok := <-lineCh:
				if !ok {
					t.Fatalf("SSE stream closed before %s", desc)
				}
				if pred(line) {
					return line
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for %s", desc)
			}
		}
	}

	// Expect initial `: ping` heartbeat.
	waitLine(func(s string) bool { return s == ": ping" }, "initial heartbeat")

	if got := broker.SubscriberCount(); got != 1 {
		t.Fatalf("got subscriber count %d, want 1", got)
	}

	// Broadcast resources/updated and progress notifications.
	broker.Broadcast("notifications/resources/updated", map[string]any{
		"uri": "fw://routes",
	})
	broker.Broadcast("notifications/progress", map[string]any{
		"progressToken": "build-42",
		"progress":      1,
		"total":         2,
		"message":       "compiling wasm",
	})

	data1 := waitLine(func(s string) bool { return strings.HasPrefix(s, "data: ") }, "resources/updated data frame")
	data2 := waitLine(func(s string) bool { return strings.HasPrefix(s, "data: ") }, "progress data frame")

	var notif1, notif2 struct {
		JSONRPC string         `json:"jsonrpc"`
		Method  string         `json:"method"`
		Params  map[string]any `json:"params"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(data1, "data: ")), &notif1); err != nil {
		t.Fatalf("unmarshal notif1: %v", err)
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(data2, "data: ")), &notif2); err != nil {
		t.Fatalf("unmarshal notif2: %v", err)
	}

	if notif1.JSONRPC != "2.0" || notif1.Method != "notifications/resources/updated" {
		t.Errorf("got notif1 %+v, want jsonrpc=2.0 method=notifications/resources/updated", notif1)
	}
	if notif1.Params["uri"] != "fw://routes" {
		t.Errorf("got notif1 uri %v, want fw://routes", notif1.Params["uri"])
	}

	if notif2.JSONRPC != "2.0" || notif2.Method != "notifications/progress" {
		t.Errorf("got notif2 %+v, want jsonrpc=2.0 method=notifications/progress", notif2)
	}
	if notif2.Params["progressToken"] != "build-42" {
		t.Errorf("got notif2 progressToken %v, want build-42", notif2.Params["progressToken"])
	}

	// Disconnect client and assert subscriber cleanup completes cleanly.
	cancelReq()
	_ = resp.Body.Close()

	deadline := time.Now().Add(2 * time.Second)
	for broker.SubscriberCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("got subscriber count %d after disconnect, want 0", broker.SubscriberCount())
		}
		runtime.Gosched()
	}
	<-scanErrCh
}

func TestSSEBrokerSubscribeZeroGoroutineLeak(t *testing.T) {
	broker := NewSSEBroker()

	// Warm up runtime before sampling baseline goroutines.
	runtime.GC()
	baseline := runtime.NumGoroutine()

	for range 25 {
		ctx, cancel := context.WithCancel(context.Background())
		ch, unsub := broker.Subscribe(ctx)
		broker.Broadcast("notifications/progress", map[string]any{"progress": 1})
		msg := <-ch
		if !bytes.Contains(msg, []byte("notifications/progress")) {
			t.Fatalf("got payload %s, want notifications/progress", msg)
		}
		unsub()
		cancel()
	}

	if got := broker.SubscriberCount(); got != 0 {
		t.Fatalf("got subscriber count %d, want 0", got)
	}

	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > baseline+2 {
		if time.Now().After(deadline) {
			t.Fatalf("goroutine leak detected: got %d, baseline %d", runtime.NumGoroutine(), baseline)
		}
		runtime.Gosched()
	}
}
