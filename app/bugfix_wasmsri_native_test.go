//go:build !js || !wasm

package app

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

// bugfixWasmSRITag returns the first tag that starts with prefix in doc, up to
// and including its closing '>', or "" when absent.
func bugfixWasmSRITag(doc, prefix string) string {
	i := strings.Index(doc, prefix)
	if i < 0 {
		return ""
	}
	j := strings.IndexByte(doc[i:], '>')
	if j < 0 {
		return doc[i:]
	}
	return doc[i : i+j+1]
}

// TestBugfixWasmPreloadHasNoIntegrity covers the SSR shell: the Wasm preload
// link must not carry integrity (Chrome ignores it on as="fetch" and warns),
// and the digest must reach the loader through the fw-wasm-sri meta tag that
// the loader reads before the preload link.
func TestBugfixWasmPreloadHasNoIntegrity(t *testing.T) {
	const sri = "sha384-bugfixwasmsri"
	mux := router.New()
	mux.Handle("/", func(context.Context, *router.Context) h.Node { return h.P(h.T("home")) })
	a := New(mux)
	rec := httptest.NewRecorder()
	refs := assetRefs{buildHash: "b", wasm: "app.test.wasm", sri: map[string]string{"app.test.wasm": sri}}
	if _, err := a.renderToStreamWithOpts(context.Background(), rec, httptest.NewRequest("GET", "/", nil), "", refs, 0, false); err != nil {
		t.Fatalf("render: %v", err)
	}
	doc := rec.Body.String()

	preload := bugfixWasmSRITag(doc, `<link rel="preload" as="fetch"`)
	if preload == "" {
		t.Fatalf("no wasm preload link in document")
	}
	if strings.Contains(preload, "integrity") {
		t.Fatalf("preload link carries integrity: got %s, want none", preload)
	}
	meta := bugfixWasmSRITag(doc, `<meta name="fw-wasm-sri"`)
	if !strings.Contains(meta, sri) {
		t.Fatalf("fw-wasm-sri meta: got %q, want it to contain %q", meta, sri)
	}
}
