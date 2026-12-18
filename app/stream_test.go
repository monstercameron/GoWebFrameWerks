//go:build !js || !wasm

package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestRenderToStreamPanicInChunkGoroutineRecovered(t *testing.T) {
	var onErrCalled atomic.Bool
	mux := router.New()
	mux.Handle("/panic-chunk", func(ctx context.Context, _ *router.Context) h.Node {
		slowRes := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(15 * time.Millisecond)
			return "ok", nil
		})
		return h.Div(
			h.Suspense(h.Span(h.T("Loading...")), func(childCtx context.Context) h.Node {
				// First pass returns pending AwaitNode; once resource resolves in chunk
				// goroutine / reactive re-run, panic inside the chunk rendering path.
				return h.Await(slowRes, func(_ context.Context, _ rx.Read[string]) h.Node {
					panic("secret-internal-boom")
				})
			}),
		)
	})

	a := New(mux, WithOnError(func(_ context.Context, err error) {
		if err != nil && strings.Contains(err.Error(), "secret-internal-boom") {
			onErrCalled.Store(true)
		}
	}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/panic-chunk", nil)
	if err := a.RenderToStream(context.Background(), rec, req); err != nil {
		t.Fatalf("RenderToStream returned unexpected error: %v", err)
	}

	body := rec.Body.String()
	if !strings.Contains(body, `data-fw-suspense="1"`) {
		t.Fatalf("expected suspense placeholder in stream, got: %s", body)
	}
	if !strings.Contains(body, `<template data-fw-err="1">`) {
		t.Fatalf("expected error chunk template for recovered panic, got: %s", body)
	}
	if strings.Contains(body, "secret-internal-boom") {
		t.Fatalf("streamed error chunk must sanitize panic message, got: %s", body)
	}
	if !strings.HasSuffix(body, "</body></html>") {
		t.Fatalf("expected stream to finish cleanly with </body></html>, got: %s", body)
	}
	if !onErrCalled.Load() {
		t.Errorf("expected WithOnError callback to receive recovered PanicError")
	}
}

func TestRenderToStreamPanicSyncInChunkChildRecovered(t *testing.T) {
	mux := router.New()
	mux.Handle("/panic-sync", func(ctx context.Context, _ *router.Context) h.Node {
		slowRes := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(10 * time.Millisecond)
			return "ready", nil
		})
		var calls atomic.Int32
		return h.Suspense(h.Span(h.T("Loading...")), func(context.Context) h.Node {
			// Pass 1 (shell): calls == 1 -> returns pending Await so chunk is deferred.
			// Pass 2 (chunk goroutine): calls > 1 -> panics synchronously in awaitSuspenseChunk.
			if calls.Add(1) > 1 {
				panic("chunk-goroutine-sync-panic")
			}
			return h.Await(slowRes, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.T(v.Peek())
			})
		})
	})

	a := New(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/panic-sync", nil)
	if err := a.RenderToStream(context.Background(), rec, req); err != nil {
		t.Fatalf("RenderToStream returned unexpected error: %v", err)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<template data-fw-err="1">`) {
		t.Fatalf("expected <template data-fw-err=\"1\">, got: %s", body)
	}
	if strings.Contains(body, "chunk-goroutine-sync-panic") {
		t.Fatalf("streamed error chunk must sanitize panic value, got: %s", body)
	}
}

func TestRenderToStreamNestedAwaitThreeLevelsDeep(t *testing.T) {
	mux := router.New()
	mux.Handle("/nested-await", func(ctx context.Context, _ *router.Context) h.Node {
		res := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(20 * time.Millisecond)
			return "Deep Resolved Value", nil
		})
		return h.Div(
			h.Suspense(h.Span(h.T("Loading nested...")), func(context.Context) h.Node {
				return h.Div(
					h.Section(
						h.Article(
							h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
								return h.P(h.T(v.Peek()))
							}),
						),
					),
				)
			}),
		)
	})

	a := New(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/nested-await", nil)
	_, err := a.renderToStreamWithOpts(context.Background(), rec, req, "", assetRefs{buildHash: "b1"}, 2*time.Second, false)
	if err != nil {
		t.Fatalf("renderToStreamWithOpts error: %v", err)
	}

	body := rec.Body.String()
	if !strings.Contains(body, `data-fw-suspense="1"`) || !strings.Contains(body, "Loading nested...") {
		t.Fatalf("expected initial suspense fallback, got: %s", body)
	}
	if !strings.Contains(body, `<template data-fw-chunk="1">`) {
		t.Fatalf("expected streamed chunk 1, got: %s", body)
	}
	if !strings.Contains(body, `<div><section><article>`) || !strings.Contains(body, `<p>Deep Resolved Value</p>`) {
		t.Fatalf("expected 3-level nested AwaitNode content in streamed chunk, got: %s", body)
	}
}

func TestRenderToStreamPerRuleCSSChunkEmission(t *testing.T) {
	baseAndHover := css.Style(css.Color("green"), css.Hover(css.Color("lime")))
	secondStyle := css.Style(css.Padding("12px"))

	mux := router.New()
	mux.Handle("/css-chunk", func(ctx context.Context, _ *router.Context) h.Node {
		res := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(15 * time.Millisecond)
			return "Styled Chunk", nil
		})
		return h.Suspense(h.Span(h.T("Waiting...")), func(context.Context) h.Node {
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.Div(baseAndHover, h.Span(secondStyle, h.T(v.Peek())))
			})
		})
	})

	a := New(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/css-chunk", nil)
	_, err := a.renderToStreamWithOpts(context.Background(), rec, req, "", assetRefs{buildHash: "b1"}, 2*time.Second, false)
	if err != nil {
		t.Fatalf("renderToStreamWithOpts error: %v", err)
	}

	body := rec.Body.String()
	const prefix = `<script type="application/json" data-fw-css-chunk="1">`
	start := strings.Index(body, prefix)
	if start < 0 {
		t.Fatalf("missing data-fw-css-chunk script in body: %s", body)
	}
	rest := body[start+len(prefix):]
	end := strings.Index(rest, "</script>")
	if end < 0 {
		t.Fatalf("unterminated data-fw-css-chunk script")
	}

	var rules []cssChunkRule
	if err := json.Unmarshal([]byte(rest[:end]), &rules); err != nil {
		t.Fatalf("unmarshal css chunk json: %v (raw=%s)", err, rest[:end])
	}
	if len(rules) < 3 {
		t.Fatalf("expected at least 3 individual CSS rules (base, hover, padding), got %d: %+v", len(rules), rules)
	}

	seenLayers := make(map[string]bool)
	seenHashes := make(map[string]bool)
	for _, r := range rules {
		if r.Hash == "" || r.Layer == "" || r.Rule == "" {
			t.Errorf("incomplete cssChunkRule: %+v", r)
		}
		if strings.HasPrefix(r.Rule, "@layer") {
			t.Errorf("individual cssChunkRule should not bundle @layer wrapper/prelude: %+v", r)
		}
		seenLayers[r.Layer] = true
		seenHashes[r.Hash] = true
	}
	if !seenLayers["fw-base"] || !seenLayers["fw-base-state"] {
		t.Errorf("expected both fw-base and fw-base-state layers in chunk rules, got %+v", seenLayers)
	}
	if len(seenHashes) != len(rules) {
		t.Errorf("expected unique hash per rule, got %d unique hashes for %d rules", len(seenHashes), len(rules))
	}
}

func TestStaticRCDATABindTextEmitsDataFW(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	txt := rx.New("hello")
	num := rx.New(7)

	tree := h.Div(
		h.Textarea(h.BindText(txt.Get)),
		h.Option(h.BindInt(num.Get)),
		h.Title(h.BindText(txt.Get)),
		h.Style(h.BindText(txt.Get)),
	)

	got := RenderNodeSSR(ctx, tree, nil, nil, nil)
	for _, want := range []string{
		`<textarea data-fw="0">hello</textarea>`,
		`<option data-fw="1">7</option>`,
		`<title data-fw="2">hello</title>`,
		`<style data-fw="3">hello</style>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("SSR output missing %q: %s", want, got)
		}
	}
}

func TestSSRMarkersForErrorBoundarySuspenseAndAwait(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	readyRes := rx.NewResource(ctx, func(context.Context) (string, error) {
		return "done", nil
	})
	// Wait briefly so resource is ready synchronously in Pass 1.
	deadline := time.Now().Add(time.Second)
	for {
		if _, ok := readyRes.Ready(rx.Untracked()); ok || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}

	tree := h.Div(
		h.ErrorBoundary(
			func(err error, _ func()) h.Node { return h.T(err.Error()) },
			func(context.Context) h.Node { return h.Span(h.T("ok")) },
		),
		h.Suspense(
			h.T("wait"),
			func(context.Context) h.Node {
				return h.Await(readyRes, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.Span(h.T(v.Peek()))
				})
			},
		),
	)

	got := RenderNodeSSR(ctx, tree, nil, nil, nil)
	for _, want := range []string{
		`<!--$eb:0--><span>ok</span><!--/$eb:0-->`,
		`<!--$sus:1-->`,
		`<!--$aw:1:0--><span>done</span><!--/$aw:1:0-->`,
		`<!--/$sus:1-->`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("SSR output missing %q in: %s", want, got)
		}
	}
}

type publicTestErr struct {
	internal string
	public   string
}

func (e publicTestErr) Error() string         { return e.internal }
func (e publicTestErr) PublicMessage() string { return e.public }

func TestRenderToStreamResourceInsideSuspenseResolvesOnce(t *testing.T) {
	var fetches atomic.Int32
	mux := router.New()
	mux.Handle("/inner-resource", func(_ context.Context, _ *router.Context) h.Node {
		return h.Suspense(h.Span(h.T("Loading inner...")), func(childCtx context.Context) h.Node {
			res := rx.NewResource(childCtx, func(context.Context) (string, error) {
				fetches.Add(1)
				time.Sleep(15 * time.Millisecond)
				return "inner-resolved", nil
			})
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.P(h.T(v.Peek()))
			})
		})
	})

	a := New(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/inner-resource", nil)
	_, err := a.renderToStreamWithOpts(context.Background(), rec, req, "", assetRefs{buildHash: "b1"}, 500*time.Millisecond, false)
	if err != nil {
		t.Fatalf("renderToStreamWithOpts error: %v", err)
	}

	body := rec.Body.String()
	if !strings.Contains(body, `<template data-fw-chunk="1">`) || !strings.Contains(body, `<p>inner-resolved</p></template>`) && !strings.Contains(body, `<p>inner-resolved</p><!--/$aw:`) {
		t.Fatalf("expected inner resource to resolve cleanly in streamed chunk, got: %s", body)
	}
	if strings.Contains(body, `data-fw-err`) {
		t.Fatalf("unexpected error template in stream: %s", body)
	}
	if got := fetches.Load(); got > 2 {
		t.Fatalf("resource recreated in loop: fetches=%d, want <= 2", got)
	}
}

func TestRenderToStreamSanitizesAwaitErrorAndReportsFullError(t *testing.T) {
	var reported atomic.Value
	mux := router.New()
	mux.Handle("/secret-err", func(ctx context.Context, _ *router.Context) h.Node {
		errRes := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(10 * time.Millisecond)
			return "", errors.New("secret db password leaked")
		})
		pubRes := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(10 * time.Millisecond)
			return "", publicTestErr{internal: "secret sql trace", public: "item unavailable"}
		})
		return h.Div(
			h.Suspense(h.T("wait1"), func(context.Context) h.Node {
				return h.Await(errRes, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.T(v.Peek())
				})
			}),
			h.Suspense(h.T("wait2"), func(context.Context) h.Node {
				return h.Await(pubRes, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.T(v.Peek())
				})
			}),
		)
	})

	a := New(mux, WithOnError(func(_ context.Context, err error) {
		if err != nil && strings.Contains(err.Error(), "secret db password") {
			reported.Store(err.Error())
		}
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/secret-err", nil)
	if err := a.RenderToStream(context.Background(), rec, req); err != nil {
		t.Fatalf("RenderToStream error: %v", err)
	}

	body := rec.Body.String()
	if strings.Contains(body, "secret db password") || strings.Contains(body, "secret sql trace") {
		t.Fatalf("raw server error leaked to client stream: %s", body)
	}
	if !strings.Contains(body, `<template data-fw-err="1">`) ||
		!strings.Contains(body, "FW-SSR-STREAM-ERR") ||
		!strings.Contains(body, "internal server error") {
		t.Fatalf("expected sanitized FW-SSR-STREAM-ERR payload for chunk 1, got: %s", body)
	}
	if !strings.Contains(body, `<template data-fw-err="2">`) || !strings.Contains(body, "item unavailable") {
		t.Fatalf("expected explicit PublicMessage payload for chunk 2, got: %s", body)
	}
	if got, _ := reported.Load().(string); !strings.Contains(got, "secret db password leaked") {
		t.Fatalf("expected WithOnError to receive real error, got %q", got)
	}
}

func TestBufferedSSRFailedAwaitRoutesToErrorBoundaryAndOnError(t *testing.T) {
	t.Run("with_error_boundary", func(t *testing.T) {
		var reported atomic.Value
		mux := router.New()
		mux.Handle("/buf-eb", func(ctx context.Context, _ *router.Context) h.Node {
			return h.ErrorBoundary(
				func(err error, _ func()) h.Node {
					return h.Div(h.T("Boundary Caught: " + err.Error()))
				},
				func(ebCtx context.Context) h.Node {
					return h.Suspense(h.T("Loading..."), func(suspCtx context.Context) h.Node {
						res := rx.NewResource(suspCtx, func(context.Context) (string, error) {
							time.Sleep(10 * time.Millisecond)
							return "", errors.New("await boom")
						})
						return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
							return h.T(v.Peek())
						})
					})
				},
			)
		})

		a := New(mux, WithOnError(func(_ context.Context, err error) {
			if err != nil {
				reported.Store(err.Error())
			}
		}))
		res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/buf-eb", nil))
		if err != nil {
			t.Fatalf("RenderToString error: %v", err)
		}
		if res.Status != http.StatusOK {
			t.Fatalf("got status %d, want 200 when ErrorBoundary handles failure", res.Status)
		}
		if !strings.Contains(res.HTML, "Boundary Caught: await boom") {
			t.Fatalf("expected ErrorBoundary fallback in HTML, got: %s", res.HTML)
		}
		if got, _ := reported.Load().(string); got != "await boom" {
			t.Fatalf("expected WithOnError to receive 'await boom', got %q", got)
		}
	})

	t.Run("without_error_boundary_sets_500_and_reports", func(t *testing.T) {
		var reported atomic.Value
		mux := router.New()
		mux.Handle("/buf-no-eb", func(ctx context.Context, _ *router.Context) h.Node {
			res := rx.NewResource(ctx, func(context.Context) (string, error) {
				return "", errors.New("unhandled await fail")
			})
			// Wait for resource failure to settle before Pass 1.
			deadline := time.Now().Add(time.Second)
			for res.Err(rx.Untracked()) == nil && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.T(v.Peek())
			})
		})

		a := New(mux, WithOnError(func(_ context.Context, err error) {
			if err != nil {
				reported.Store(err.Error())
			}
		}))
		res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/buf-no-eb", nil))
		if err != nil {
			t.Fatalf("RenderToString error: %v", err)
		}
		if res.Status != http.StatusInternalServerError {
			t.Fatalf("got status %d, want 500 for unhandled failed Await", res.Status)
		}
		if got, _ := reported.Load().(string); got != "unhandled await fail" {
			t.Fatalf("expected WithOnError to receive 'unhandled await fail', got %q", got)
		}
	})
}

func TestRenderToStreamUnicodeCaseFoldBodySplit(t *testing.T) {
	mux := router.New()
	mux.Handle("/unicode", func(ctx context.Context, _ *router.Context) h.Node {
		res := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(10 * time.Millisecond)
			return "streamed-ok", nil
		})
		// Turkish dotted capital I (İ, expands on strings.ToLower) and Kelvin sign (K, shrinks on strings.ToLower)
		return h.Div(
			h.P(h.T("İstanbul 300K İİİİ KK")),
			h.Suspense(h.Span(h.T("loading")), func(context.Context) h.Node {
				return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.Span(h.T(v.Peek()))
				})
			}),
		)
	})

	// Use uppercase </BODY> in custom document to verify ASCII case-insensitive backward scan.
	upperDoc := func(_ context.Context, s DocumentSlots) h.Node {
		return h.Elem("HTML",
			h.Elem("HEAD", s.Head, s.Styles),
			h.Elem("BODY", s.Body, s.BootScripts),
		)
	}
	a := New(mux, WithDocument(upperDoc))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/unicode", nil)
	if err := a.RenderToStream(context.Background(), rec, req); err != nil {
		t.Fatalf("RenderToStream error: %v", err)
	}
	body := rec.Body.String()
	if !utf8.ValidString(body) {
		t.Fatalf("streamed HTML is not valid UTF-8")
	}
	chunkIdx := strings.Index(body, `<template data-fw-chunk="1">`)
	closeBodyIdx := strings.LastIndex(body, "</BODY>")
	if chunkIdx < 0 || closeBodyIdx < 0 || chunkIdx >= closeBodyIdx {
		t.Fatalf("expected chunk template immediately before </BODY>, chunkIdx=%d closeBodyIdx=%d body=%s", chunkIdx, closeBodyIdx, body)
	}
	if !strings.HasSuffix(body, "</BODY></HTML>") {
		t.Fatalf("expected intact </BODY></HTML> suffix, got tail: %q", body[max(0, len(body)-40):])
	}
}

func TestPreWasmStreamSwapScriptExposesDisconnectHook(t *testing.T) {
	if !strings.Contains(preWasmStreamSwapScript, "window.__FW_DISCONNECT_STREAM_SWAP__") {
		t.Fatalf("preWasmStreamSwapScript missing window.__FW_DISCONNECT_STREAM_SWAP__ hook: %s", preWasmStreamSwapScript)
	}
	if !strings.Contains(preWasmStreamSwapScript, ".disconnect()") {
		t.Fatalf("preWasmStreamSwapScript missing observer disconnect(): %s", preWasmStreamSwapScript)
	}
}

func TestStreamingPreWasmSwapperDefaultsWithCSPNonce(t *testing.T) {
	mux := router.New()
	mux.Handle("/stream", func(ctx context.Context, _ *router.Context) h.Node {
		res := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(10 * time.Millisecond)
			return "loaded-chunk", nil
		})
		return h.Suspense(h.Span(h.T("loading")), func(context.Context) h.Node {
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.Span(h.T(v.Peek()))
			})
		})
	})
	mux.Handle("/static", func(context.Context, *router.Context) h.Node {
		return h.P(h.T("no-suspense"))
	})
	a := New(mux)

	t.Run("default_handler_with_csp_nonce_emits_nonced_swapper", func(t *testing.T) {
		hnd := a.Handler()
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/stream", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		nonces := extractCSPNonces(rec.Header())
		if len(nonces) != 1 || nonces[0] == "" {
			t.Fatalf("expected 1 CSP nonce, got %v (header=%q)", nonces, rec.Header().Get("Content-Security-Policy"))
		}
		body := rec.Body.String()
		wantTag := `<script nonce="` + nonces[0] + `">` + preWasmStreamSwapScript + `</script>`
		if !strings.Contains(body, wantTag) {
			t.Fatalf("expected nonced pre-Wasm swapper script by default, got: %s", body)
		}
	})

	t.Run("nonceless_strict_csp_omits_inline_swapper_script", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			opts []HandlerOption
		}{
			{"default_nonceless", []HandlerOption{WithCSPNonce(func(*http.Request) string { return "" })}},
			{"explicit_opt_in_still_blocked_without_nonce", []HandlerOption{WithCSPNonce(func(*http.Request) string { return "" }), WithPreWasmStreamSwap()}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				hnd := a.Handler(tc.opts...)
				rec := httptest.NewRecorder()
				hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/stream", nil))
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200", rec.Code)
				}
				csp := rec.Header().Get("Content-Security-Policy")
				if strings.Contains(csp, "'nonce-") {
					t.Fatalf("nonceless Strict-CSP must not emit empty nonce directive: %q", csp)
				}
				body := rec.Body.String()
				if strings.Contains(body, "__FW_DISCONNECT_STREAM_SWAP__") || strings.Contains(body, "MutationObserver") {
					t.Fatalf("nonceless Strict-CSP must omit inline pre-Wasm swapper script: %s", body)
				}
				if strings.Contains(body, "<script>") || strings.Contains(body, "<script nonce=") {
					t.Fatalf("nonceless Strict-CSP emitted executable inline <script>: %s", body)
				}
			})
		}
	})

	t.Run("explicit_opt_out_omits_swapper_even_with_csp_nonce", func(t *testing.T) {
		hnd := a.Handler(WithoutPreWasmStreamSwap())
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/stream", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if len(extractCSPNonces(rec.Header())) != 1 {
			t.Fatalf("expected CSP nonce header to remain active")
		}
		if strings.Contains(rec.Body.String(), "__FW_DISCONNECT_STREAM_SWAP__") {
			t.Fatalf("WithoutPreWasmStreamSwap must omit swapper script")
		}
	})

	t.Run("no_pending_suspense_omits_swapper", func(t *testing.T) {
		hnd := a.Handler()
		rec := httptest.NewRecorder()
		hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "__FW_DISCONNECT_STREAM_SWAP__") {
			t.Fatalf("static route without pending Suspense should not emit swapper script")
		}
	})
}
