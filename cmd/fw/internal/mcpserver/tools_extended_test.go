package mcpserver

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func newExtendedTestServer(t *testing.T, dir string, cfg config.Config) (*Server, http.Handler) {
	t.Helper()
	if cfg.SchemaVersion == 0 {
		cfg = config.Default()
	}
	srv := New(Options{
		ProjectDir: dir,
		Config:     cfg,
		MCPToken:   "ext-token",
	})
	srv.registerExtendedTools()
	return srv, srv.HTTPHandler()
}

func callExtendedTool(t *testing.T, h http.Handler, name string, args map[string]any) (rpcResponse, map[string]any) {
	t.Helper()
	rec := callMCPHTTP(t, h, "127.0.0.1:3000", "", "Bearer ext-token", "/_fw/mcp", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/call %s HTTP status got %d, want 200 (body=%s)", name, rec.Code, rec.Body.String())
	}
	return decodeToolEnvelope(t, rec)
}

func acquireTestLease(t *testing.T, h http.Handler, holder string) string {
	t.Helper()
	resp, env := callExtendedTool(t, h, "fw_lease_acquire", map[string]any{
		"holder": holder,
		"reason": "extended tool test",
		"ttlSec": 60,
	})
	if resp.Error != nil {
		t.Fatalf("acquire lease rpc error: %+v", resp.Error)
	}
	data, _ := env["data"].(map[string]any)
	leaseID, _ := data["leaseId"].(string)
	if leaseID == "" {
		t.Fatalf("expected non-empty leaseId in %v", env)
	}
	return leaseID
}

func TestExtendedMCPTools(t *testing.T) {
	t.Run("fw_export", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "dist"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "dist", "app.wasm"), []byte("wasm"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "dist", "wasm_exec.js"), []byte("wasm_exec"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "dist", "loader.js"), []byte("loader"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := config.EmitManifest(filepath.Join(dir, "dist"), config.Manifest{
			SchemaVersion: config.SchemaVersionV1,
			BuildHash:     "test123",
			Assets: config.ManifestAssets{
				Wasm:     "app.wasm",
				WasmExec: "wasm_exec.js",
				Loader:   "loader.js",
			},
		}); err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		cfg.Features.SSRMode = "csr"
		if err := config.Save(filepath.Join(dir, "fw.json"), cfg); err != nil {
			t.Fatal(err)
		}

		_, h := newExtendedTestServer(t, dir, cfg)

		// Requires write lease.
		resp, _ := callExtendedTool(t, h, "fw_export", map[string]any{
			"target": "nginx",
			"outDir": "out/nginx",
		})
		if resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
			t.Fatalf("got error %+v, want CodeLeaseRequired (%d)", resp.Error, CodeLeaseRequired)
		}

		leaseID := acquireTestLease(t, h, "export-tester")

		// Rejects path escape.
		_, env := callExtendedTool(t, h, "fw_export", map[string]any{
			"leaseId": leaseID,
			"target":  "nginx",
			"outDir":  "../outside",
		})
		if env["ok"] != false || env["code"] != "FW-MCP-PATH-ESCAPE" {
			t.Fatalf("path escape got %v, want FW-MCP-PATH-ESCAPE", env)
		}

		// Valid export inside projectDir.
		_, env = callExtendedTool(t, h, "fw_export", map[string]any{
			"leaseId": leaseID,
			"target":  "nginx",
			"outDir":  "out/nginx",
		})
		if env["ok"] != true {
			t.Fatalf("fw_export failed: %v", env)
		}
		if _, err := os.Stat(filepath.Join(dir, "out", "nginx", "nginx.conf")); err != nil {
			t.Fatalf("expected nginx.conf in out/nginx: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "out", "nginx", "_fw", "assets", "app.wasm")); err != nil {
			t.Fatalf("expected _fw/assets/app.wasm in out/nginx: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "out", "nginx", "index.html")); err != nil {
			t.Fatalf("expected index.html in out/nginx: %v", err)
		}
	})

	t.Run("fw_import_html", func(t *testing.T) {
		dir := t.TempDir()
		_, h := newExtendedTestServer(t, dir, config.Default())

		// Inline snippet with utility CSS + React hook TODO.
		_, env := callExtendedTool(t, h, "fw_import_html", map[string]any{
			"html": "const [x, setX] = useState(0);\n<div class=\"flex p-4\"><button>Save</button></div>",
		})
		if env["ok"] != true {
			t.Fatalf("fw_import_html inline failed: %v", env)
		}
		data, _ := env["data"].(map[string]any)
		goCode, _ := data["goCode"].(string)
		if !strings.Contains(goCode, "h.Div") || !strings.Contains(goCode, `css.Display("flex")`) || !strings.Contains(goCode, "h.Button") {
			t.Fatalf("unexpected goCode:\n%s", goCode)
		}
		todos, _ := data["todos"].([]any)
		if len(todos) == 0 {
			t.Fatalf("expected todos for useState, got %v", data)
		}
		warnings, _ := data["warnings"].([]any)
		if len(warnings) == 0 {
			t.Fatalf("expected warnings when todos > 0, got %v", data)
		}

		// File input inside projectDir.
		htmlPath := filepath.Join(dir, "snippet.html")
		if err := os.WriteFile(htmlPath, []byte(`<section><p>Hello</p></section>`), 0o644); err != nil {
			t.Fatal(err)
		}
		_, env = callExtendedTool(t, h, "fw_import_html", map[string]any{
			"file": "snippet.html",
		})
		if env["ok"] != true {
			t.Fatalf("fw_import_html file failed: %v", env)
		}
		data, _ = env["data"].(map[string]any)
		if !strings.Contains(data["goCode"].(string), "h.Section") {
			t.Fatalf("expected h.Section in %s", data["goCode"])
		}

		// Path escape rejection.
		_, env = callExtendedTool(t, h, "fw_import_html", map[string]any{
			"file": "../secret.html",
		})
		if env["code"] != "FW-MCP-PATH-ESCAPE" {
			t.Fatalf("got %v, want FW-MCP-PATH-ESCAPE", env)
		}

		// Missing args.
		_, env = callExtendedTool(t, h, "fw_import_html", map[string]any{})
		if env["code"] != "FW-MCP-INVALID-ARGS" {
			t.Fatalf("got %v, want FW-MCP-INVALID-ARGS", env)
		}
	})

	t.Run("fw_doclint", func(t *testing.T) {
		dir := t.TempDir()
		docsDir := filepath.Join(dir, "docs")
		if err := os.MkdirAll(docsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(docsDir, "ok.md"), []byte("# OK\n\n```go\npackage main\nfunc main() {}\n```\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, h := newExtendedTestServer(t, dir, config.Default())

		_, env := callExtendedTool(t, h, "fw_doclint", map[string]any{
			"rootDir": "docs",
		})
		if env["ok"] != true {
			t.Fatalf("fw_doclint failed: %v", env)
		}
		data, _ := env["data"].(map[string]any)
		if data["ok"] != true || int(data["filesScanned"].(float64)) != 1 {
			t.Fatalf("got %v, want ok=true filesScanned=1", data)
		}

		// Add broken markdown to verify diagnostics.
		if err := os.WriteFile(filepath.Join(docsDir, "bad.md"), []byte("See [missing](nope.md)\n\n```go\nfunc broken( {\n```\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, env = callExtendedTool(t, h, "fw_doclint", map[string]any{})
		data, _ = env["data"].(map[string]any)
		if data["ok"] != false {
			t.Fatalf("expected data.ok=false for broken docs, got %v", data)
		}
		diags, _ := data["diagnostics"].([]any)
		if len(diags) < 2 {
			t.Fatalf("expected at least 2 diagnostics, got %v", diags)
		}

		// Path escape rejection.
		_, env = callExtendedTool(t, h, "fw_doclint", map[string]any{
			"rootDir": "../outside",
		})
		if env["code"] != "FW-MCP-PATH-ESCAPE" {
			t.Fatalf("got %v, want FW-MCP-PATH-ESCAPE", env)
		}
	})

	t.Run("fw_symbolicate", func(t *testing.T) {
		dir := t.TempDir()
		sym := map[string]any{
			"functions": map[string]string{
				"1":  "runtime.gopanic",
				"7":  "github.com/monstercameron/GoWebFrameWerks/rx.(*Signal[int]).Set",
				"42": "main.handleSave",
			},
		}
		rawSym, _ := json.Marshal(sym)
		if err := os.WriteFile(filepath.Join(dir, "app.sym.json"), rawSym, 0o644); err != nil {
			t.Fatal(err)
		}

		_, h := newExtendedTestServer(t, dir, config.Default())
		trace := strings.Join([]string{
			"panic: boom",
			"wasm-function[42]",
			"\t/app/ui/save.go:18 +0x10",
			"wasm-function[7]",
			"\t/sdk/rx/signal.go:92 +0x22",
			"wasm-function[1]",
			"\t/usr/local/go/src/runtime/panic.go:770 +0x132",
		}, "\n")

		_, env := callExtendedTool(t, h, "fw_symbolicate", map[string]any{
			"symFile": "app.sym.json",
			"trace":   trace,
		})
		if env["ok"] != true {
			t.Fatalf("fw_symbolicate failed: %v", env)
		}
		data, _ := env["data"].(map[string]any)
		symTrace, _ := data["symbolicatedTrace"].(string)
		if !strings.Contains(symTrace, "main.handleSave") || !strings.Contains(symTrace, "github.com/monstercameron/GoWebFrameWerks/rx.(*Signal[int]).Set") {
			t.Fatalf("expected symbolicated function names in trace:\n%s", symTrace)
		}
		buckets, _ := data["buckets"].(map[string]any)
		if len(buckets["app"].([]any)) != 1 || len(buckets["framework"].([]any)) != 1 || len(buckets["platform"].([]any)) != 1 {
			t.Fatalf("unexpected 3-bucket classification: %v", buckets)
		}

		// Path escape rejection.
		_, env = callExtendedTool(t, h, "fw_symbolicate", map[string]any{
			"symFile": "../outside.sym.json",
			"trace":   trace,
		})
		if env["code"] != "FW-MCP-PATH-ESCAPE" {
			t.Fatalf("got %v, want FW-MCP-PATH-ESCAPE", env)
		}
	})

	t.Run("fw_reprobuild", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/repro\n\ngo 1.27.0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "cmd", "client"), 0o755); err != nil {
			t.Fatal(err)
		}
		mainGo := "//go:build js && wasm\n\npackage main\n\nfunc main() {}\n"
		if err := os.WriteFile(filepath.Join(dir, "cmd", "client", "main.go"), []byte(mainGo), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		if err := config.Save(filepath.Join(dir, "fw.json"), cfg); err != nil {
			t.Fatal(err)
		}

		_, h := newExtendedTestServer(t, dir, cfg)
		_, env := callExtendedTool(t, h, "fw_reprobuild", map[string]any{
			"pkg": "./cmd/client",
		})
		if env["ok"] != true {
			t.Fatalf("fw_reprobuild failed: %v", env)
		}
		data, _ := env["data"].(map[string]any)
		if data["reproducible"] != true {
			t.Fatalf("expected reproducible=true, got %v", data)
		}
		h1, _ := data["sha256Run1"].(string)
		h2, _ := data["sha256Run2"].(string)
		if len(h1) != 64 || h1 != h2 {
			t.Fatalf("expected matching 64-hex digests, got run1=%q run2=%q", h1, h2)
		}
	})

	t.Run("fw_scaffold_new", func(t *testing.T) {
		dir := t.TempDir()
		_, h := newExtendedTestServer(t, dir, config.Default())

		// dryRun succeeds without a write lease and writes nothing.
		_, env := callExtendedTool(t, h, "fw_scaffold_new", map[string]any{
			"name":   "myapp",
			"dryRun": true,
		})
		if env["ok"] != true {
			t.Fatalf("fw_scaffold_new dryRun failed: %v", env)
		}
		if _, err := os.Stat(filepath.Join(dir, "myapp")); !os.IsNotExist(err) {
			t.Fatalf("dryRun should not create directory, stat err=%v", err)
		}

		// Non-dryRun requires lease.
		resp, _ := callExtendedTool(t, h, "fw_scaffold_new", map[string]any{
			"name": "myapp",
		})
		if resp.Error == nil || resp.Error.Code != CodeLeaseRequired {
			t.Fatalf("got error %+v, want CodeLeaseRequired", resp.Error)
		}

		leaseID := acquireTestLease(t, h, "scaffold-tester")

		// Invalid name / path traversal rejected.
		_, env = callExtendedTool(t, h, "fw_scaffold_new", map[string]any{
			"leaseId": leaseID,
			"name":    "../escape",
		})
		if env["code"] != "FW-MCP-INVALID-ARGS" {
			t.Fatalf("got %v, want FW-MCP-INVALID-ARGS", env)
		}

		// Real scaffold creates canonical files inside ProjectDir.
		_, env = callExtendedTool(t, h, "fw_scaffold_new", map[string]any{
			"leaseId": leaseID,
			"name":    "myapp",
		})
		if env["ok"] != true {
			t.Fatalf("fw_scaffold_new failed: %v", env)
		}
		for _, rel := range []string{"fw.json", "go.mod", "shared/rpc.go", "ui/app.go", "cmd/client/main.go", "cmd/server/main.go"} {
			if _, err := os.Stat(filepath.Join(dir, "myapp", filepath.FromSlash(rel))); err != nil {
				t.Fatalf("expected scaffolded file %s: %v", rel, err)
			}
		}
	})

	t.Run("fw_error_code_lookup", func(t *testing.T) {
		dir := t.TempDir()
		_, h := newExtendedTestServer(t, dir, config.Default())

		// Exact lookup from built-in catalog.
		_, env := callExtendedTool(t, h, "fw_error_code_lookup", map[string]any{
			"code": "fw-rx-cycle",
		})
		if env["ok"] != true {
			t.Fatalf("fw_error_code_lookup failed: %v", env)
		}
		data, _ := env["data"].(map[string]any)
		if int(data["count"].(float64)) != 1 {
			t.Fatalf("expected count=1, got %v", data)
		}
		codes, _ := data["codes"].([]any)
		first, _ := codes[0].(map[string]any)
		if first["code"] != "FW-RX-CYCLE" || first["family"] != "rx" || first["recoverable"] != false {
			t.Fatalf("unexpected entry: %v", first)
		}

		// Family filter.
		_, env = callExtendedTool(t, h, "fw_error_code_lookup", map[string]any{
			"family": "rpc",
		})
		data, _ = env["data"].(map[string]any)
		if int(data["count"].(float64)) < 5 {
			t.Fatalf("expected multiple rpc codes, got %v", data)
		}

		// Unknown code.
		_, env = callExtendedTool(t, h, "fw_error_code_lookup", map[string]any{
			"code": "FW-DOES-NOT-EXIST",
		})
		if env["code"] != "FW-MCP-ERRCODE-NOT-FOUND" {
			t.Fatalf("got %v, want FW-MCP-ERRCODE-NOT-FOUND", env)
		}

		// Custom docs/error-codes.md in projectDir is parsed when present.
		if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
			t.Fatal(err)
		}
		md := "| Code | Family | Recoverable | Headline | Remediation |\n| --- | --- | --- | --- | --- |\n| `FW-RX-CUSTOM` | `rx` | true | Custom headline | Custom fix |\n"
		if err := os.WriteFile(filepath.Join(dir, "docs", "error-codes.md"), []byte(md), 0o644); err != nil {
			t.Fatal(err)
		}
		_, env = callExtendedTool(t, h, "fw_error_code_lookup", map[string]any{
			"code": "FW-RX-CUSTOM",
		})
		if env["ok"] != true {
			t.Fatalf("expected docs/error-codes.md lookup to succeed, got %v", env)
		}
		data, _ = env["data"].(map[string]any)
		if data["source"] != "docs/error-codes.md" {
			t.Fatalf("got source=%v, want docs/error-codes.md", data["source"])
		}
	})

	t.Run("flag_injection_and_symlink_escape_rejected", func(t *testing.T) {
		dir := t.TempDir()
		outside := t.TempDir()
		if err := os.WriteFile(filepath.Join(outside, "secret.html"), []byte("<p>secret</p>"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outside, "secret.sym.json"), []byte(`{"functions":{"1":"secret"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outside, "secret.wasm"), []byte("wasm"), 0o644); err != nil {
			t.Fatal(err)
		}

		cfg := config.Default()
		cfg.Features.SSRMode = "csr"
		if err := config.Save(filepath.Join(dir, "fw.json"), cfg); err != nil {
			t.Fatal(err)
		}
		_, h := newExtendedTestServer(t, dir, cfg)
		leaseID := acquireTestLease(t, h, "sec-tester")

		// Flag injection in fw_reprobuild pkg.
		_, env := callExtendedTool(t, h, "fw_reprobuild", map[string]any{
			"pkg": "-toolexec=/bin/sh",
		})
		if env["ok"] != false || env["code"] != "FW-MCP-INVALID-ARGS" {
			t.Fatalf("fw_reprobuild -toolexec got %+v, want FW-MCP-INVALID-ARGS", env)
		}

		// Flag injection and path escape in fw_size_analyze wasmPath.
		_, env = callExtendedTool(t, h, "fw_size_analyze", map[string]any{
			"wasmPath": "-toolexec=evil",
		})
		if env["ok"] != false || env["code"] != "FW-MCP-INVALID-ARGS" {
			t.Fatalf("fw_size_analyze -toolexec got %+v, want FW-MCP-INVALID-ARGS", env)
		}
		_, env = callExtendedTool(t, h, "fw_size_analyze", map[string]any{
			"wasmPath": "../outside.wasm",
		})
		if env["ok"] != false || env["code"] != "FW-MCP-PATH-ESCAPE" {
			t.Fatalf("fw_size_analyze traversal got %+v, want FW-MCP-PATH-ESCAPE", env)
		}

		// Symlink / junction escape checks (use NTFS junction fallback on Windows if os.Symlink requires elevation).
		linkDir := filepath.Join(dir, "escape_link")
		if err := os.Symlink(outside, linkDir); err != nil {
			if runtime.GOOS != "windows" {
				t.Skipf("os.Symlink unavailable on this host: %v", err)
			}
			if jErr := exec.Command("cmd", "/c", "mklink", "/J", linkDir, outside).Run(); jErr != nil {
				t.Skipf("symlink and junction unavailable on this host: %v / %v", err, jErr)
			}
		}

		_, env = callExtendedTool(t, h, "fw_symbolicate", map[string]any{
			"symFile": "escape_link/secret.sym.json",
			"trace":   "wasm-function[1]\n\t/app/main.go:1 +0x1",
		})
		if env["code"] != "FW-MCP-PATH-ESCAPE" {
			t.Fatalf("fw_symbolicate symlink escape got %+v, want FW-MCP-PATH-ESCAPE", env)
		}

		_, env = callExtendedTool(t, h, "fw_import_html", map[string]any{
			"file": "escape_link/secret.html",
		})
		if env["code"] != "FW-MCP-PATH-ESCAPE" {
			t.Fatalf("fw_import_html symlink escape got %+v, want FW-MCP-PATH-ESCAPE", env)
		}

		_, env = callExtendedTool(t, h, "fw_export", map[string]any{
			"leaseId": leaseID,
			"target":  "nginx",
			"outDir":  "escape_link/out",
		})
		if env["code"] != "FW-MCP-PATH-ESCAPE" {
			t.Fatalf("fw_export symlink escape got %+v, want FW-MCP-PATH-ESCAPE", env)
		}

		_, env = callExtendedTool(t, h, "fw_size_analyze", map[string]any{
			"wasmPath": "escape_link/secret.wasm",
		})
		if env["code"] != "FW-MCP-PATH-ESCAPE" {
			t.Fatalf("fw_size_analyze symlink escape got %+v, want FW-MCP-PATH-ESCAPE", env)
		}
	})
}
