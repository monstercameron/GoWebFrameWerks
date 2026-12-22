//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// TestAssetSymbolMapsAreNotServed checks that /_fw/assets never serves a symbol
// or source map, base name or precompressed sidecar, while the bundle itself
// still resolves. The maps stay on disk, where fw symbolicate reads them.
func TestAssetSymbolMapsAreNotServed(t *testing.T) {
	const manifest = `{"buildHash":"2ac8f868ae00","assets":{"wasm":"app.2ac8f868ae00.wasm","wasmExec":"wasm_exec.js","loader":"loader.js"},"sri":{}}`
	fsys := fstest.MapFS{
		"fw-manifest.json":             {Data: []byte(manifest)},
		"app.2ac8f868ae00.wasm":        {Data: []byte("\x00asm")},
		"app.2ac8f868ae00.sym.json":    {Data: []byte(`{"functions":{}}`)},
		"app.2ac8f868ae00.sym.json.br": {Data: []byte("br-bytes")},
		"app.2ac8f868ae00.wasm.map":    {Data: []byte(`{"version":3}`)},
		"wasm_exec.js":                 {Data: []byte("")},
		"loader.js":                    {Data: []byte("")},
	}
	mux := router.New()
	mux.HandleIndex(func(context.Context, *router.Context) h.Node { return h.Div(h.T("page")) })
	hnd := New(mux).Handler(WithAssets(fsys))
	for _, path := range []string{
		"/_fw/assets/app.2ac8f868ae00.sym.json",
		"/_fw/assets/app.2ac8f868ae00.sym.json.br",
		"/_fw/assets/app.2ac8f868ae00.wasm.map",
	} {
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_fw/assets/app.2ac8f868ae00.wasm", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("GET the bundle = %d, want 200", rec.Code)
	}
}
