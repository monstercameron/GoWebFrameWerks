package mcpserver

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func newHeadlessTestServer(t *testing.T, dir string) (*Server, http.Handler) {
	t.Helper()
	if err := config.Save(filepath.Join(dir, "fw.json"), config.Default()); err != nil {
		t.Fatal(err)
	}
	srv := New(Options{
		ProjectDir: dir,
		MCPToken:   "headless-test-token",
	})
	return srv, srv.HTTPHandler()
}

func callHeadlessTool(t *testing.T, h http.Handler, id int, args map[string]any) (rpcResponse, map[string]any) {
	t.Helper()
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer headless-test-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "fw_verify_headless",
			"arguments": args,
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP status got %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	return decodeToolEnvelope(t, rec)
}

func TestHeadlessToolRegisteredAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	_, h := newHeadlessTestServer(t, dir)

	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer headless-test-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list HTTP status got %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"fw_verify_headless"`) {
		t.Fatalf("tools/list missing fw_verify_headless: %s", rec.Body.String())
	}
}

func TestHeadlessInputValidationAndTimeoutClamp(t *testing.T) {
	dir := t.TempDir()
	_, h := newHeadlessTestServer(t, dir)

	badPkgs := []struct {
		name string
		pkg  string
	}{
		{name: "flag injection", pkg: "-exec=evil"},
		{name: "short flag", pkg: "-v"},
		{name: "parent traversal", pkg: "../outside"},
		{name: "nested traversal", pkg: "./sub/../../outside"},
		{name: "backslash traversal", pkg: `./sub\..\outside`},
		{name: "unix absolute path", pkg: "/etc/passwd"},
		{name: "windows drive path", pkg: "C:/Windows/System32"},
		{name: "external module path", pkg: "github.com/other/pkg"},
		{name: "std package", pkg: "std"},
		{name: "whitespace injection", pkg: "./... -v"},
		{name: "shell metachar", pkg: "./app;id"},
		{name: "empty segment", pkg: "./a//b"},
		{name: "control char", pkg: "./app\n-v"},
	}

	for i, tc := range badPkgs {
		t.Run("pkg/"+tc.name, func(t *testing.T) {
			resp, env := callHeadlessTool(t, h, 10+i, map[string]any{"pkg": tc.pkg})
			if resp.Error != nil {
				t.Fatalf("unexpected rpc error: %+v", resp.Error)
			}
			if env["ok"] != false || env["code"] != "FW-MCP-HEADLESS-INVALID-PKG" {
				t.Fatalf("expected FW-MCP-HEADLESS-INVALID-PKG for %q, got %+v", tc.pkg, env)
			}
		})
	}

	badRuns := []struct {
		name string
		run  string
	}{
		{name: "flag injection", run: "-v"},
		{name: "invalid regex", run: "[unclosed"},
		{name: "newline control char", run: "TestA\nTestB"},
		{name: "overly long filter", run: strings.Repeat("a", maxHeadlessRunFilterLen+1)},
	}

	for i, tc := range badRuns {
		t.Run("run/"+tc.name, func(t *testing.T) {
			resp, env := callHeadlessTool(t, h, 100+i, map[string]any{"run": tc.run})
			if resp.Error != nil {
				t.Fatalf("unexpected rpc error: %+v", resp.Error)
			}
			if env["ok"] != false || env["code"] != "FW-MCP-HEADLESS-INVALID-RUN" {
				t.Fatalf("expected FW-MCP-HEADLESS-INVALID-RUN for %q, got %+v", tc.run, env)
			}
		})
	}

	// Verify timeout clamping helper bounds.
	if got := clampHeadlessTimeout(map[string]any{}); got != defaultHeadlessTimeoutSec {
		t.Errorf("default timeout got %d, want %d", got, defaultHeadlessTimeoutSec)
	}
	if got := clampHeadlessTimeout(map[string]any{"timeoutSec": float64(1)}); got != minHeadlessTimeoutSec {
		t.Errorf("low timeout clamp got %d, want %d", got, minHeadlessTimeoutSec)
	}
	if got := clampHeadlessTimeout(map[string]any{"timeoutSec": float64(-10)}); got != minHeadlessTimeoutSec {
		t.Errorf("negative timeout clamp got %d, want %d", got, minHeadlessTimeoutSec)
	}
	if got := clampHeadlessTimeout(map[string]any{"timeoutSec": float64(42)}); got != 42 {
		t.Errorf("in-range timeout got %d, want 42", got)
	}
	if got := clampHeadlessTimeout(map[string]any{"timeoutSec": float64(999)}); got != maxHeadlessTimeoutSec {
		t.Errorf("high timeout clamp got %d, want %d", got, maxHeadlessTimeoutSec)
	}
}

func TestHeadlessVerifyPassAndFailDiagnostics(t *testing.T) {
	dir := t.TempDir()
	goMod := "module example.com/headlessdemo\n\ngo 1.24\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}

	appDir := filepath.Join(dir, "app")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}

	passingTest := `package app_test

import "testing"

func TestCounterPass(t *testing.T) {
	if 1+1 != 2 {
		t.Fatal("math broken")
	}
}

func TestCounterSkip(t *testing.T) {
	t.Skip("intentionally skipped in headless demo")
}
`
	if err := os.WriteFile(filepath.Join(appDir, "counter_test.go"), []byte(passingTest), 0o644); err != nil {
		t.Fatal(err)
	}

	_, h := newHeadlessTestServer(t, dir)

	// 1. Passing execution (no write lease required).
	resp, env := callHeadlessTool(t, h, 200, map[string]any{
		"pkg":        "./app",
		"timeoutSec": 30,
	})
	if resp.Error != nil {
		t.Fatalf("unexpected rpc error: %+v", resp.Error)
	}
	if env["ok"] != true {
		b, _ := json.Marshal(env)
		t.Fatalf("expected MCP envelope ok=true, got %s", b)
	}
	data := env["data"].(map[string]any)
	if data["ok"] != true {
		t.Fatalf("expected data.ok=true, got %+v", data)
	}
	if got := int(data["passed"].(float64)); got != 1 {
		t.Fatalf("passed got %d, want 1", got)
	}
	if got := int(data["failed"].(float64)); got != 0 {
		t.Fatalf("failed got %d, want 0", got)
	}
	if got := int(data["skipped"].(float64)); got != 1 {
		t.Fatalf("skipped got %d, want 1", got)
	}
	if got := int64(data["durationMs"].(float64)); got < 0 {
		t.Fatalf("durationMs got %d, want >= 0", got)
	}
	if failures, ok := data["failures"].([]any); !ok || len(failures) != 0 {
		t.Fatalf("expected empty failures slice, got %+v", data["failures"])
	}
	if hint, _ := data["hint"].(string); hint == "" {
		t.Fatal("expected non-empty hint")
	}

	// 2. Failing test with causal trace extraction and -run filter.
	failingTest := `package app_test

import "testing"

func TestCounterPass(t *testing.T) {}

func TestBrokenCounter(t *testing.T) {
	t.Log("causal trace: click #inc -> signal count remained 0")
	t.Fatalf("expected count=1, got 0")
}
`
	if err := os.WriteFile(filepath.Join(appDir, "counter_test.go"), []byte(failingTest), 0o644); err != nil {
		t.Fatal(err)
	}

	resp, env = callHeadlessTool(t, h, 201, map[string]any{
		"pkg": "./...",
		"run": "Test(CounterPass|BrokenCounter)",
	})
	if resp.Error != nil {
		t.Fatalf("unexpected rpc error: %+v", resp.Error)
	}
	if env["ok"] != true {
		t.Fatalf("expected MCP transport envelope ok=true, got %+v", env)
	}
	data = env["data"].(map[string]any)
	if data["ok"] != false {
		t.Fatalf("expected data.ok=false, got %+v", data)
	}
	if got := int(data["passed"].(float64)); got != 1 {
		t.Fatalf("passed got %d, want 1", got)
	}
	if got := int(data["failed"].(float64)); got != 1 {
		t.Fatalf("failed got %d, want 1", got)
	}
	failures, ok := data["failures"].([]any)
	if !ok || len(failures) != 1 {
		t.Fatalf("expected 1 failure, got %+v", data["failures"])
	}
	f0 := failures[0].(map[string]any)
	if got := f0["pkg"]; got != "example.com/headlessdemo/app" {
		t.Errorf("failure pkg got %v, want example.com/headlessdemo/app", got)
	}
	if got := f0["test"]; got != "TestBrokenCounter" {
		t.Errorf("failure test got %v, want TestBrokenCounter", got)
	}
	outStr, _ := f0["output"].(string)
	if !strings.Contains(outStr, "causal trace: click #inc") || !strings.Contains(outStr, "expected count=1, got 0") {
		t.Errorf("failure output missing expected trace/message: %q", outStr)
	}

	// 3. Compilation error produces structured failure diagnostics.
	brokenBuild := `package app_test

import "testing"

func TestBrokenBuild(t *testing.T) {
	_ = undefinedSymbolForHeadlessTest
}
`
	if err := os.WriteFile(filepath.Join(appDir, "counter_test.go"), []byte(brokenBuild), 0o644); err != nil {
		t.Fatal(err)
	}

	resp, env = callHeadlessTool(t, h, 202, map[string]any{
		"pkg": "./app",
	})
	if resp.Error != nil {
		t.Fatalf("unexpected rpc error: %+v", resp.Error)
	}
	data = env["data"].(map[string]any)
	if data["ok"] != false {
		t.Fatalf("expected data.ok=false on build failure, got %+v", data)
	}
	failures, ok = data["failures"].([]any)
	if !ok || len(failures) == 0 {
		t.Fatalf("expected build failure diagnostic, got %+v", data)
	}
	b0 := failures[0].(map[string]any)
	if out, _ := b0["output"].(string); !strings.Contains(out, "undefinedSymbolForHeadlessTest") {
		t.Errorf("build failure output missing compiler diagnostic: %q", out)
	}
}
