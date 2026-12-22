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

func renderClientLoadPage(t *testing.T, opts ...Option) string {
	t.Helper()
	const manifest = `{"buildHash":"abc123def456","assets":{"wasm":"app.abc123def456.wasm","wasmExec":"wasm_exec.js","loader":"loader.js"},"sri":{"app.abc123def456.wasm":"sha384-AAAA"}}`
	fsys := fstest.MapFS{
		"fw-manifest.json":      {Data: []byte(manifest)},
		"app.abc123def456.wasm": {Data: []byte("\x00asm")},
		"wasm_exec.js":          {Data: []byte("")},
		"loader.js":             {Data: []byte("")},
	}
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.Div(h.T("page")) })
	a := New(mux, opts...)
	rec := httptest.NewRecorder()
	a.Handler(WithAssets(fsys)).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	return rec.Body.String()
}

// TestClientLoadPreloadAndMode checks the default (eager with a low-priority
// preload) and the deferred modes (no preload, so the loader's fetch is the
// only download of the module).
func TestClientLoadPreloadAndMode(t *testing.T) {
	const preload = `<link rel="preload" as="fetch" href="/_fw/assets/app.abc123def456.wasm" crossorigin="anonymous" fetchpriority="low">`
	cases := []struct {
		name string
		opts []Option
		want []string
		none []string
	}{
		{
			name: "default is eager with low priority",
			want: []string{preload, `<meta name="fw-load" content="eager">`, `<meta name="fw-wasm" content="/_fw/assets/app.abc123def456.wasm">`},
		},
		{
			name: "after paint has no preload",
			opts: []Option{WithClientLoad(LoadAfterPaint)},
			want: []string{`<meta name="fw-load" content="after-paint">`, `<meta name="fw-wasm" content="/_fw/assets/app.abc123def456.wasm">`},
			none: []string{`rel="preload"`},
		},
		{
			name: "idle has no preload",
			opts: []Option{WithClientLoad(LoadIdle)},
			want: []string{`<meta name="fw-load" content="idle">`},
			none: []string{`rel="preload"`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page := renderClientLoadPage(t, tc.opts...)
			for _, w := range tc.want {
				if !strings.Contains(page, w) {
					t.Errorf("document lacks %q", w)
				}
			}
			for _, w := range tc.none {
				if strings.Contains(page, w) {
					t.Errorf("document contains %q", w)
				}
			}
		})
	}
}
