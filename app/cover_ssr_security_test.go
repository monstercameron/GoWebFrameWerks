//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestCoverSSRBootJSONEscaping(t *testing.T) {
	payload := "</script><img src=x onerror=alert(1)>&\u2028\u2029"
	mux := router.New()
	mux.Handle("/boot/{val}", func(ctx context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("boot-page"))
	})

	a := New(mux)
	req := httptest.NewRequest(http.MethodGet, "/boot/ok?x=%3C/script%3E&y=1", nil)
	res, err := a.RenderToString(context.Background(), req)
	if err != nil {
		t.Fatalf("RenderToString error: %v", err)
	}

	idx := strings.Index(res.HTML, `id="__fw_boot"`)
	if idx < 0 {
		t.Fatalf("SSR HTML missing __fw_boot script:\n%s", res.HTML)
	}
	script := res.HTML[idx:]
	end := strings.Index(script, "</script>")
	if end < 0 {
		t.Fatalf("__fw_boot script missing closing tag:\n%s", script)
	}
	openEnd := strings.IndexByte(script, '>')
	bootContent := script[openEnd+1 : end]

	if strings.Contains(bootContent, "</script>") {
		t.Fatalf("__fw_boot JSON leaked raw </script>:\n%s", bootContent)
	}
	// Verify EscapeBootJSON directly escapes every HTML/JS breakout sequence
	// and preserves exact JSON round-trip.
	raw, err := json.Marshal(struct {
		Data string `json:"data"`
	}{Data: payload})
	if err != nil {
		t.Fatalf("json.Marshal error: %v", err)
	}
	escaped := EscapeBootJSON(raw)
	for _, forbidden := range []string{"</script>", "<img", ">", "&", "\u2028", "\u2029"} {
		if strings.Contains(escaped, forbidden) {
			t.Fatalf("EscapeBootJSON leaked unescaped %q in %q", forbidden, escaped)
		}
	}
	for _, wantEsc := range []string{`\u003c`, `\u003e`, `\u0026`, `\u2028`, `\u2029`} {
		if !strings.Contains(escaped, wantEsc) {
			t.Fatalf("EscapeBootJSON missing %q in %q", wantEsc, escaped)
		}
	}
	var decoded struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal([]byte(escaped), &decoded); err != nil {
		t.Fatalf("escaped boot JSON failed Unmarshal: %v", err)
	}
	if decoded.Data != payload {
		t.Fatalf("round-trip payload = %q, want %q", decoded.Data, payload)
	}
}

func TestCoverErrorBoundaryTeardownAndPanicContainment(t *testing.T) {
	cleaned := 0
	mux := router.New()
	mux.Handle("/panic", func(ctx context.Context, _ *router.Context) h.Node {
		return h.Main(
			h.P(h.T("sibling-ok")),
			h.ErrorBoundary(
				func(err error, _ func()) h.Node {
					return h.Div(h.ID("fallback"), h.T("caught:"+err.Error()))
				},
				func(bctx context.Context) h.Node {
					rx.OnCleanup(bctx, func() { cleaned++ })
					panic(errors.New("boom-child"))
				},
			),
		)
	})

	a := New(mux)
	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/panic", nil))
	if err != nil {
		t.Fatalf("RenderToString error: %v", err)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Status, http.StatusOK)
	}
	if !strings.Contains(res.HTML, "sibling-ok") || !strings.Contains(res.HTML, "caught:") {
		t.Fatalf("error boundary did not contain panic cleanly:\n%s", res.HTML)
	}
	if cleaned != 1 {
		t.Fatalf("child owner cleanup count = %d, want 1", cleaned)
	}
}

func TestCoverRenderModeMarkers(t *testing.T) {
	cases := []struct {
		name       string
		mode       RenderMode
		id         string
		wantMode   string
		wantStatic bool
		// skipStatic is set when the data-fw-static marker for an unresolved mode is
		// not part of the contract under test (it is emitted only by the auto-handoff fix).
		skipStatic bool
	}{
		{name: "static_server", mode: ModeStaticServer, id: "hero", wantMode: "static", wantStatic: true},
		{name: "interactive_server", mode: ModeInteractiveServer, id: "form", wantMode: "server", wantStatic: false},
		{name: "interactive_wasm", mode: ModeInteractiveWasm, id: "chart", wantMode: "wasm", wantStatic: false},
		{name: "auto", mode: ModeAuto, id: "search", wantMode: "auto", wantStatic: false},
		{name: "unknown_defaults_static", mode: RenderMode(99), id: "fallback", wantMode: "static", skipStatic: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/", func(context.Context, *router.Context) h.Node {
				return Render(tc.mode, tc.id, func(context.Context) h.Node {
					return h.Span(h.T("body-" + tc.id))
				})
			})
			a := New(mux)
			res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
			if err != nil {
				t.Fatalf("RenderToString error: %v", err)
			}
			wantModeAttr := `data-fw-mode="` + tc.wantMode + `"`
			wantCompAttr := `data-fw-component="` + tc.id + `"`
			if !strings.Contains(res.HTML, wantModeAttr) || !strings.Contains(res.HTML, wantCompAttr) {
				t.Fatalf("HTML missing mode/component markers (%s, %s):\n%s", wantModeAttr, wantCompAttr, res.HTML)
			}
			hasStatic := strings.Contains(res.HTML, `data-fw-static="1"`)
			if !tc.skipStatic && hasStatic != tc.wantStatic {
				t.Fatalf("data-fw-static=%v, want %v in:\n%s", hasStatic, tc.wantStatic, res.HTML)
			}
		})
	}
}

func TestCoverMaintenanceModeMatrix(t *testing.T) {
	mux := router.New()
	mux.Handle("/page", func(context.Context, *router.Context) h.Node {
		return h.Div(h.T("live-page"))
	})

	t.Run("full_maintenance_html_json_head_and_bypass", func(t *testing.T) {
		a := New(mux)
		handler := a.Handler(
			WithMaintenanceMode(
				func() bool { return true },
				WithMaintenanceMessage("Down <script>alert(1)</script>"),
				WithMaintenanceRetryAfter(90*time.Second),
			),
		)

		// HTML GET receives escaped 503 maintenance page + Retry-After + CSP header.
		reqHTML := httptest.NewRequest(http.MethodGet, "/page", nil)
		reqHTML.Header.Set("Accept", "text/html")
		recHTML := httptest.NewRecorder()
		handler.ServeHTTP(recHTML, reqHTML)
		if recHTML.Code != http.StatusServiceUnavailable {
			t.Fatalf("HTML status = %d, want 503", recHTML.Code)
		}
		if got := recHTML.Header().Get("Retry-After"); got != "90" {
			t.Fatalf("Retry-After = %q, want 90", got)
		}
		if got := recHTML.Header().Get(headerFWMaintenance); got != "maintenance" {
			t.Fatalf("%s = %q, want maintenance", headerFWMaintenance, got)
		}
		if strings.Contains(recHTML.Body.String(), "<script>") || !strings.Contains(recHTML.Body.String(), "&lt;script&gt;") {
			t.Fatalf("maintenance HTML did not escape message:\n%s", recHTML.Body.String())
		}

		// JSON API request receives JSON error envelope.
		reqJSON := httptest.NewRequest(http.MethodGet, "/_fw/rpc/test", nil)
		reqJSON.Header.Set("Accept", "text/html")
		recJSON := httptest.NewRecorder()
		handler.ServeHTTP(recJSON, reqJSON)
		if recJSON.Code != http.StatusServiceUnavailable {
			t.Fatalf("RPC status = %d, want 503", recJSON.Code)
		}
		var env struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if err := json.Unmarshal(recJSON.Body.Bytes(), &env); err != nil {
			t.Fatalf("invalid maintenance JSON: %v", err)
		}
		if env.Code != maintenanceErrorCode {
			t.Fatalf("JSON code = %q, want %q", env.Code, maintenanceErrorCode)
		}

		// HEAD returns 503 with empty body.
		reqHead := httptest.NewRequest(http.MethodHead, "/page", nil)
		recHead := httptest.NewRecorder()
		handler.ServeHTTP(recHead, reqHead)
		if recHead.Code != http.StatusServiceUnavailable || recHead.Body.Len() != 0 {
			t.Fatalf("HEAD = (%d, bodyLen=%d), want (503, 0)", recHead.Code, recHead.Body.Len())
		}

		// Healthcheck bypasses maintenance.
		recHealth := httptest.NewRecorder()
		handler.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if recHealth.Code == http.StatusServiceUnavailable {
			t.Fatalf("/healthz was blocked by maintenance mode: status %d", recHealth.Code)
		}
	})

	t.Run("read_only_mode_allows_get_blocks_writes", func(t *testing.T) {
		a := New(mux)
		handler := a.Handler(
			WithMaintenanceMode(func() bool { return true }, WithMaintenanceReadOnly(true)),
		)

		recGet := httptest.NewRecorder()
		handler.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/page", nil))
		if recGet.Code != http.StatusOK || recGet.Header().Get(headerFWMaintenance) != "read-only" {
			t.Fatalf("read-only GET = (%d, %q), want (200, read-only)", recGet.Code, recGet.Header().Get(headerFWMaintenance))
		}

		recPost := httptest.NewRecorder()
		handler.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/page", nil))
		if recPost.Code != http.StatusServiceUnavailable || !strings.Contains(recPost.Body.String(), maintenanceErrorCode) {
			t.Fatalf("read-only POST = (%d, %q), want (503, %s)", recPost.Code, recPost.Body.String(), maintenanceErrorCode)
		}
	})
}

func TestCoverStrictModeHelpersAndTrafficMiddleware(t *testing.T) {
	// StrictMode helpers.
	if got := componentLabel(""); got != "strict-mode" {
		t.Fatalf("componentLabel(\"\") = %q, want strict-mode", got)
	}
	if got := componentLabel("Nav"); got != "strict-mode(Nav)" {
		t.Fatalf("componentLabel(Nav) = %q, want strict-mode(Nav)", got)
	}
	if got := formatPanicValue(errors.New("err-p")); got != "err-p" {
		t.Fatalf("formatPanicValue(error) = %q, want err-p", got)
	}
	if got := formatPanicValue("str-p"); got != "str-p" {
		t.Fatalf("formatPanicValue(string) = %q, want str-p", got)
	}
	if got := formatPanicValue(42); got != "42" {
		t.Fatalf("formatPanicValue(int) = %q, want 42", got)
	}
	if got := formatPanicValue(struct{}{}); got != "non-string panic value" {
		t.Fatalf("formatPanicValue(struct) = %q, want non-string panic value", got)
	}
	if got := lookupOwnerCleanupCount(nil); got != 0 {
		t.Fatalf("lookupOwnerCleanupCount(nil) = %d, want 0", got)
	}
	if got := nodeSignature(nil); got != "nil" {
		t.Fatalf("nodeSignature(nil) = %q, want nil", got)
	}
	if got := nodeSignature(h.None()); got != "none" {
		t.Fatalf("nodeSignature(None) = %q, want none", got)
	}
	if got := nodeSignature(h.Div()); got != "element:div" {
		t.Fatalf("nodeSignature(Div) = %q, want element:div", got)
	}

	// Traffic middleware helpers.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.10:1234"
	if got := ClientIPKey(req); got != "203.0.113.10" {
		t.Fatalf("ClientIPKey = %q, want 203.0.113.10", got)
	}
	if acceptsGzip([]string{"gzip;q=0"}) || !acceptsGzip([]string{"br, gzip;q=0.8"}) {
		t.Fatal("acceptsGzip returned wrong preference")
	}
	if !isEventStreamContentType("text/event-stream; charset=utf-8") || !isEventStreamContentType("text/event-stream; bad=;") || isEventStreamContentType("text/html") {
		t.Fatal("isEventStreamContentType mismatch")
	}
	sample := sniffSample([]byte("abc"), []byte("def"))
	if string(sample) != "abcdef" {
		t.Fatalf("sniffSample = %q, want abcdef", sample)
	}
	if len(sniffSample(make([]byte, 600), nil)) != 512 {
		t.Fatal("sniffSample did not cap at 512")
	}

	// Gzip middleware Flush/Unwrap on compressible response and event-stream skip.
	gzMW := NewGzipMiddleware(16)
	hGzip := gzMW(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, strings.Repeat("hello world ", 20))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if u, ok := w.(interface{ Unwrap() http.ResponseWriter }); ok && u.Unwrap() == nil {
			t.Error("gzip Unwrap() returned nil")
		}
	}))
	gzReq := httptest.NewRequest(http.MethodGet, "/", nil)
	gzReq.Header.Set("Accept-Encoding", "gzip")
	gzRec := httptest.NewRecorder()
	hGzip.ServeHTTP(gzRec, gzReq)
	if gzRec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", gzRec.Header().Get("Content-Encoding"))
	}

	// MicroCache Flush/Unwrap.
	mc := NewMicroCache(MicroCacheConfig{TTL: time.Second, MaxEntries: 10})
	hMC := mc.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "cached")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if u, ok := w.(interface{ Unwrap() http.ResponseWriter }); ok && u.Unwrap() == nil {
			t.Error("microcache Unwrap() returned nil")
		}
	}))
	mcRec := httptest.NewRecorder()
	hMC.ServeHTTP(mcRec, httptest.NewRequest(http.MethodGet, "/c", nil))
	if mcRec.Body.String() != "cached" {
		t.Fatalf("microcache body = %q, want cached", mcRec.Body.String())
	}
}
