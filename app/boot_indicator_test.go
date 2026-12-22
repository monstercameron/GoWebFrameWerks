//go:build !js || !wasm

package app

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func renderBootPage(t *testing.T, opts ...Option) string {
	t.Helper()
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.Div(h.T("page")) })
	a := New(mux, opts...)
	res, err := a.RenderToString(context.Background(), httptest.NewRequest("GET", "/", nil))
	if err != nil {
		t.Fatalf("RenderToString: %v", err)
	}
	return res.HTML
}

func TestBootIndicatorOffLeavesDocumentUnchanged(t *testing.T) {
	page := renderBootPage(t)
	for _, absent := range []string{"data-fw-boot-indicator", "fw-boot-track", "fw-boot-slide"} {
		if strings.Contains(page, absent) {
			t.Fatalf("document without WithBootIndicator contains %q", absent)
		}
	}
}

func TestBootIndicatorMarkupAndStyles(t *testing.T) {
	page := renderBootPage(t, WithBootIndicator())
	for _, want := range []string{
		`data-fw-boot-indicator`,
		`role="progressbar"`,
		`aria-label="Loading application"`,
		`aria-valuemax="100"`,
		`role="alert"`,
		`html[data-fw-boot=loading] .fw-boot`,
		`html[data-fw-boot=ready] .fw-boot`,
		`html[data-fw-boot=error] .fw-boot`,
		`animation:fw-boot-in 0.01s linear 0.3s forwards`,
		`var(--fw-boot-fill, var(--fw-accent, #2563eb))`,
		`(prefers-reduced-motion: reduce)`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("indicator document lacks %q", want)
		}
	}
}

// TestBootIndicatorSizeMeta checks that the decoded Wasm size from the manifest
// reaches the document as fw-wasm-size, the progress total the loader uses.
func TestBootIndicatorSizeMeta(t *testing.T) {
	const manifest = `{"buildHash":"abc123def456","assets":{"wasm":"app.abc123def456.wasm","wasmExec":"wasm_exec.js","loader":"loader.js"},"sri":{"app.abc123def456.wasm":"sha384-AAAA"},"sizes":{"app.abc123def456.wasm":1572864}}`
	fsys := fstest.MapFS{
		"fw-manifest.json":      {Data: []byte(manifest)},
		"app.abc123def456.wasm": {Data: []byte("\x00asm")},
		"wasm_exec.js":          {Data: []byte("")},
		"loader.js":             {Data: []byte("")},
	}
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.Div(h.T("page")) })
	a := New(mux)
	hd := a.Handler(WithAssets(fsys))
	rec := httptest.NewRecorder()
	hd.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `<meta name="fw-wasm-size" content="1572864">`) {
		t.Fatalf("document lacks fw-wasm-size meta from the manifest:\n%s", body)
	}
}
