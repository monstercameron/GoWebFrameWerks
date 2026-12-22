package devserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/builder"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// wasmStackFixture logs from a nested call, once through println and once as
// the text of a JavaScript Error.stack.
const wasmStackFixture = `package main

import "syscall/js"

//go:noinline
func inner() {
	println("from inner")
	js.Global().Get("console").Call("log", "trace of inner: "+js.Global().Get("Error").New().Get("stack").String())
}

//go:noinline
func outer() {
	inner()
}

func main() {
	outer()
	select {}
}
`

// TestConsoleMapsWasmFrames checks, in a managed browser and in a tab a person
// opened, that the Wasm positions of console entries come back as Go function,
// file and line from the module of the build the page fetched.
func TestConsoleMapsWasmFrames(t *testing.T) {
	if cdp.FindBrowser() == "" {
		t.Skip("no Chrome, Chromium or Edge found (set FW_CHROME to run this test)")
	}
	_, wasmExec := buildGoFixture(t)
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not found")
	}
	src := t.TempDir()
	for name, text := range map[string]string{"go.mod": "module fixture\n\ngo 1.25\n", "main.go": wasmStackFixture} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(goBin, "build", "-o", "main.wasm", ".")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	wasm, err := os.ReadFile(filepath.Join(src, "main.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	const build = "app.0123456789ab.wasm"
	files := map[string]struct{ kind, body string }{
		"/":             {"text/html; charset=utf-8", `<!doctype html><html><head><meta charset="utf-8"></head><body><script src="/_fw/dev/client.js"></script><script src="/wasm_exec.js"></script><script src="/boot.js"></script></body></html>`},
		"/wasm_exec.js": {"text/javascript", string(wasmExec)},
		"/boot.js":      {"text/javascript", `const go = new Go(); WebAssembly.instantiateStreaming(fetch("/` + build + `"), go.importObject).then((r) => go.run(r.instance));`},
		"/" + build:     {"application/wasm", string(wasm)},
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", f.kind)
		_, _ = io.WriteString(w, f.body)
	}))
	t.Cleanup(upstream.Close)
	ss := startFixtureDevServer(t, upstream.URL)
	outDir := builder.DevOutDir(ss.dir)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, build), wasm, 0o600); err != nil {
		t.Fatal(err)
	}

	check := func(t *testing.T, sid, source string) {
		waitConsoleMatch(t, ss, sid, map[string]any{"contains": "trace of inner"})
		env := ss.tool(t, "fw_console", map[string]any{"sessionId": sid})
		if res := dataOf(t, env); res["source"] != source {
			t.Fatalf("result source = %v, want %s", res["source"], source)
		}
		var printed, traced bool
		for _, e := range entriesOf(t, env) {
			text, _ := e["text"].(string)
			frames := toolText(map[string]any{"stack": e["stack"]})
			if text == "from inner" {
				printed = hasGoFrame(e, "main.inner", 7) && hasGoFrame(e, "main.outer", 13)
				if !printed {
					t.Errorf("println frames = %s, want main.inner at main.go:7 and main.outer at main.go:13", frames)
				}
			}
			if strings.HasPrefix(text, "trace of inner") {
				traced = strings.Contains(text, "at main.inner (main.go:8)") && strings.Contains(text, "at main.outer (main.go:13)")
				if !traced {
					t.Errorf("Error.stack text = %q, want at main.inner (main.go:8) and at main.outer (main.go:13)", text)
				}
			}
		}
		if !printed || !traced {
			t.Errorf("entries: %s", toolText(env))
		}
	}

	t.Run("managed", func(t *testing.T) {
		lease := dataOf(t, ss.tool(t, "fw_lease_acquire", map[string]any{"holder": "wasm-frames", "reason": "test", "ttlSec": 300}))
		open := dataOf(t, ss.tool(t, "fw_browser_open", map[string]any{"leaseId": lease["leaseId"], "url": "/"}))
		sid, _ := open["sessionId"].(string)
		defer ss.tool(t, "fw_browser_close", map[string]any{"leaseId": lease["leaseId"], "sessionId": sid})
		check(t, sid, "cdp")
	})
	t.Run("tab a person opened", func(t *testing.T) {
		_, sid := openManualTab(t, ss)
		check(t, sid, "page")
	})
}

// hasGoFrame reports whether the console entry e has a frame of function at
// line of main.go.
func hasGoFrame(e map[string]any, function string, line int) bool {
	stack, _ := e["stack"].([]any)
	for _, f := range stack {
		m, _ := f.(map[string]any)
		url, _ := m["url"].(string)
		if m["function"] == function && m["line"] == float64(line) && strings.HasSuffix(url, "/main.go") {
			return true
		}
	}
	return false
}
