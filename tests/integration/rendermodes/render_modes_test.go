//go:build !js || !wasm

package rendermodes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type decodedBoot struct {
	V      int    `json:"v"`
	Build  string `json:"build"`
	Config struct {
		ViewTransitions bool `json:"viewTransitions"`
		HashMode        bool `json:"hashMode"`
	} `json:"config"`
	Route struct {
		Pattern string            `json:"pattern"`
		Path    string            `json:"path"`
		Status  int               `json:"status"`
		Params  map[string]string `json:"params"`
		Loaders map[string]any    `json:"loaders"`
	} `json:"route"`
	CSS    []string        `json:"css"`
	Locale string          `json:"locale"`
	Flags  map[string]bool `json:"flags"`
}

func extractBootJSON(t *testing.T, htmlDoc string) decodedBoot {
	t.Helper()
	var bootTag *htmlTag
	for _, sc := range extractTags(htmlDoc, "script") {
		if id, _ := sc.attr("id"); id == "__fw_boot" {
			cp := sc
			bootTag = &cp
			break
		}
	}
	if bootTag == nil {
		t.Fatalf("document missing <script id=\"__fw_boot\">:\n%s", htmlDoc)
	}
	if typ, _ := bootTag.attr("type"); typ != "application/json" {
		t.Errorf("boot script type = %q, want %q", typ, "application/json")
	}
	var boot decodedBoot
	if err := json.Unmarshal([]byte(bootTag.body), &boot); err != nil {
		t.Fatalf("unmarshal __fw_boot JSON: %v\nraw: %s", err, bootTag.body)
	}
	return boot
}

func TestSSRModesMatrix(t *testing.T) {
	cases := []struct {
		name         string
		mode         app.SSRMode
		withManifest bool
		nonce        string
		trustedTypes bool
		coi          bool
		coep         app.COEPMode
		wantRuns     int32
		wantBodyText string
		wantHasCSS   bool
	}{
		{
			name:         "stream_manifest_nonce",
			mode:         app.SSRStream,
			withManifest: true,
			nonce:        "nStream0123456789",
			wantRuns:     1,
			wantBodyText: "Hello Render Mode",
			wantHasCSS:   true,
		},
		{
			name:         "stream_no_manifest_empty_nonce",
			mode:         app.SSRStream,
			withManifest: false,
			nonce:        "",
			wantRuns:     1,
			wantBodyText: "Hello Render Mode",
			wantHasCSS:   true,
		},
		{
			name:         "stream_trusted_types_coi_require_corp",
			mode:         app.SSRStream,
			withManifest: true,
			nonce:        "nStreamTT000001",
			trustedTypes: true,
			coi:          true,
			coep:         app.COEPRequireCorp,
			wantRuns:     1,
			wantBodyText: "Hello Render Mode",
			wantHasCSS:   true,
		},
		{
			name:         "buffered_manifest_nonce",
			mode:         app.SSRBuffered,
			withManifest: true,
			nonce:        "nBuffered012345",
			wantRuns:     1,
			wantBodyText: "Hello Render Mode",
			wantHasCSS:   true,
		},
		{
			name:         "buffered_no_manifest_trusted_types",
			mode:         app.SSRBuffered,
			withManifest: false,
			nonce:        "nBufferedTT001",
			trustedTypes: true,
			coi:          true,
			coep:         app.COEPCredentialless,
			wantRuns:     1,
			wantBodyText: "Hello Render Mode",
			wantHasCSS:   true,
		},
		{
			name:         "csr_manifest_nonce",
			mode:         app.SSRCSR,
			withManifest: true,
			nonce:        "nCSR0123456789",
			wantRuns:     0,
			wantBodyText: "",
			wantHasCSS:   false,
		},
		{
			name:         "csr_no_manifest_empty_nonce",
			mode:         app.SSRCSR,
			withManifest: false,
			nonce:        "",
			wantRuns:     0,
			wantBodyText: "",
			wantHasCSS:   false,
		},
		{
			name:         "csr_manifest_trusted_types",
			mode:         app.SSRCSR,
			withManifest: true,
			nonce:        "nCSRTT00000001",
			trustedTypes: true,
			wantRuns:     0,
			wantBodyText: "",
			wantHasCSS:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var runs atomic.Int32
			cardStyle := css.Style(css.Padding("8px"))

			mux := router.New()
			mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
				runs.Add(1)
				return h.Main(
					head.Title("Mode Check"),
					h.Div(cardStyle, h.T("Hello Render Mode")),
				)
			})

			a := app.New(mux, app.WithBuildHash("app-build-v1"))
			opts := []app.HandlerOption{
				app.WithSSRMode(tc.mode),
				fixedNonce(tc.nonce),
			}
			var mf manifestFixture
			if tc.withManifest {
				mf = newManifestAssets(t, "", nil)
				opts = append(opts, app.WithAssets(mf.fsys))
			}
			if tc.trustedTypes {
				opts = append(opts, app.WithTrustedTypes())
			}
			if tc.coi {
				opts = append(opts, app.WithCrossOriginIsolation(tc.coep))
			}

			rec := doGet(a.Handler(opts...), "/")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %v, want %v (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
			}
			if got := runs.Load(); got != tc.wantRuns {
				t.Errorf("route component runs = %v, want %v", got, tc.wantRuns)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
				t.Errorf("Content-Type = %q, want %q", ct, "text/html; charset=utf-8")
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
				t.Errorf("Cache-Control = %q, want %q", cc, "no-cache")
			}
			if xcto := rec.Header().Get("X-Content-Type-Options"); xcto != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want %q", xcto, "nosniff")
			}
			if rp := rec.Header().Get("Referrer-Policy"); rp != "strict-origin-when-cross-origin" {
				t.Errorf("Referrer-Policy = %q, want %q", rp, "strict-origin-when-cross-origin")
			}
			if rec.Header().Get(app.HeaderFWRequestID) == "" {
				t.Error("missing X-FW-Request-ID header")
			}

			csp := rec.Header().Get("Content-Security-Policy")
			body := rec.Body.String()
			if !strings.HasPrefix(body, "<!DOCTYPE html>") {
				t.Errorf("HTML missing <!DOCTYPE html> prefix: %.60q", body)
			}
			assertStrictCSPScriptsAndStyles(t, csp, body, tc.nonce)

			if tc.trustedTypes {
				dirs := parseCSPDirectives(csp)
				if !containsToken(dirs["require-trusted-types-for"], "'script'") {
					t.Errorf("CSP %q missing require-trusted-types-for 'script'", csp)
				}
				if !containsToken(dirs["trusted-types"], app.TrustedTypesPolicyName) {
					t.Errorf("CSP %q missing trusted-types %s", csp, app.TrustedTypesPolicyName)
				}
				if got := strings.Count(csp, "trusted-types "); got != 1 {
					t.Errorf("CSP trusted-types directive count = %v, want %v", got, 1)
				}
			}
			if tc.coi {
				if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
					t.Errorf("COOP = %q, want %q", got, "same-origin")
				}
				wantCOEP := "credentialless"
				if tc.coep == app.COEPRequireCorp {
					wantCOEP = "require-corp"
				}
				if got := rec.Header().Get("Cross-Origin-Embedder-Policy"); got != wantCOEP {
					t.Errorf("COEP = %q, want %q", got, wantCOEP)
				}
			}

			if tc.wantBodyText != "" && !strings.Contains(body, tc.wantBodyText) {
				t.Errorf("body missing %q:\n%s", tc.wantBodyText, body)
			}
			if tc.mode == app.SSRCSR {
				if !strings.Contains(body, `<div id="app"></div>`) {
					t.Errorf("CSR shell root is marked as server-rendered or not empty:\n%s", body)
				}
				if strings.Contains(body, "Hello Render Mode") {
					t.Errorf("CSR shell leaked SSR route content:\n%s", body)
				}
			}

			scripts := extractTags(body, "script")
			var externalSrcs []string
			var inlineExecCount int
			for _, sc := range scripts {
				if isDataBlockScript(sc) {
					continue
				}
				if src, ok := sc.attr("src"); ok {
					externalSrcs = append(externalSrcs, src)
					if _, hasDefer := sc.attr("defer"); !hasDefer {
						t.Errorf("external script %q missing defer attribute", src)
					}
					if tc.withManifest {
						assetName := strings.TrimPrefix(src, "/_fw/assets/")
						wantSRI := mf.sri[assetName]
						if gotSRI, _ := sc.attr("integrity"); gotSRI != wantSRI {
							t.Errorf("script %q integrity = %q, want %q", src, gotSRI, wantSRI)
						}
						if gotCO, _ := sc.attr("crossorigin"); gotCO != "anonymous" {
							t.Errorf("script %q crossorigin = %q, want %q", src, gotCO, "anonymous")
						}
					}
				} else {
					inlineExecCount++
				}
			}
			if inlineExecCount != 0 {
				t.Errorf("static route emitted %v inline executable scripts, want 0", inlineExecCount)
			}

			if tc.withManifest {
				wantSrcs := []string{"/_fw/assets/" + mf.wasmExec, "/_fw/assets/" + mf.loader}
				if len(externalSrcs) != len(wantSrcs) {
					t.Fatalf("external scripts = %v, want %v", externalSrcs, wantSrcs)
				}
				for i, w := range wantSrcs {
					if externalSrcs[i] != w {
						t.Errorf("external script[%d] = %q, want %q", i, externalSrcs[i], w)
					}
				}
				var foundPreload bool
				for _, link := range extractTags(body, "link") {
					if rel, _ := link.attr("rel"); rel == "preload" {
						href, _ := link.attr("href")
						if href == "/_fw/assets/"+mf.wasm {
							foundPreload = true
							// Chrome ignores integrity on as="fetch" preloads, so the
							// digest lives in the fw-wasm-sri meta tag instead.
							if gotSRI, _ := link.attr("integrity"); gotSRI != "" {
								t.Errorf("wasm preload integrity = %q, want none", gotSRI)
							}
							var gotMeta string
							for _, meta := range extractTags(body, "meta") {
								if name, _ := meta.attr("name"); name == "fw-wasm-sri" {
									gotMeta, _ = meta.attr("content")
								}
							}
							if gotMeta != mf.sri[mf.wasm] {
								t.Errorf("fw-wasm-sri meta = %q, want %q", gotMeta, mf.sri[mf.wasm])
							}
						}
					}
				}
				if !foundPreload {
					t.Errorf("missing wasm preload link for %q", mf.wasm)
				}
			} else if len(externalSrcs) != 0 {
				t.Errorf("unexpected external scripts without manifest: %v", externalSrcs)
			}

			boot := extractBootJSON(t, body)
			if boot.V != 1 {
				t.Errorf("boot.v = %v, want %v", boot.V, 1)
			}
			wantBuild := "app-build-v1"
			if tc.withManifest {
				wantBuild = mf.buildHash
			}
			if boot.Build != wantBuild {
				t.Errorf("boot.build = %q, want %q", boot.Build, wantBuild)
			}
			if tc.wantHasCSS && len(boot.CSS) == 0 {
				t.Errorf("boot.css is empty, want collected component CSS hash")
			}
			if !tc.wantHasCSS && len(boot.CSS) != 0 {
				t.Errorf("CSR boot.css = %v, want empty", boot.CSS)
			}
		})
	}
}

func TestSSRModeManifestSelectionAndOverride(t *testing.T) {
	falseVal := false
	cases := []struct {
		name         string
		manifestMode string
		preWasmSwap  *bool
		override     *app.SSRMode
		wantRuns     int32
	}{
		{name: "manifest_csr", manifestMode: "csr", wantRuns: 0},
		{name: "manifest_buffered", manifestMode: "buffered", wantRuns: 1},
		{name: "manifest_stream", manifestMode: "stream", wantRuns: 1},
		{name: "override_csr_beats_manifest_buffered", manifestMode: "buffered", override: modePtr(app.SSRCSR), wantRuns: 0},
		{name: "override_buffered_beats_manifest_csr", manifestMode: "csr", override: modePtr(app.SSRBuffered), wantRuns: 1},
		{name: "manifest_disables_prewasm_swap", manifestMode: "stream", preWasmSwap: &falseVal, wantRuns: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var runs atomic.Int32
			mux := router.New()
			mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
				runs.Add(1)
				return h.P(h.T("route-body"))
			})
			mf := newManifestAssets(t, tc.manifestMode, tc.preWasmSwap)
			opts := []app.HandlerOption{
				app.WithAssets(mf.fsys),
				fixedNonce("nonceManifest1"),
			}
			if tc.override != nil {
				opts = append(opts, app.WithSSRMode(*tc.override))
			}
			rec := doGet(app.New(mux).Handler(opts...), "/")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %v, want %v", rec.Code, http.StatusOK)
			}
			if got := runs.Load(); got != tc.wantRuns {
				t.Errorf("runs = %v, want %v", got, tc.wantRuns)
			}
		})
	}
}

func modePtr(m app.SSRMode) *app.SSRMode { return &m }

func TestSSRStreamSuspenseAndPreWasmSwap(t *testing.T) {
	cases := []struct {
		name            string
		mode            app.SSRMode
		nonce           string
		disableSwap     bool
		manifestNoSwap  bool
		chunkErr        error
		wantSwapScript  bool
		wantPlaceholder bool
		wantChunkTpl    bool
		wantErrTpl      bool
		wantChunkCSS    bool
	}{
		{
			name:            "stream_with_nonce_emits_nonced_swap_and_chunks",
			mode:            app.SSRStream,
			nonce:           "nStreamSwap01",
			wantSwapScript:  true,
			wantPlaceholder: true,
			wantChunkTpl:    true,
			wantChunkCSS:    true,
		},
		{
			name:            "stream_without_prewasm_swap_option",
			mode:            app.SSRStream,
			nonce:           "nStreamNoSwap",
			disableSwap:     true,
			wantSwapScript:  false,
			wantPlaceholder: true,
			wantChunkTpl:    true,
			wantChunkCSS:    true,
		},
		{
			name:            "stream_manifest_disables_prewasm_swap",
			mode:            app.SSRStream,
			nonce:           "nStreamMfNoSwap",
			manifestNoSwap:  true,
			wantSwapScript:  false,
			wantPlaceholder: true,
			wantChunkTpl:    true,
			wantChunkCSS:    true,
		},
		{
			name:            "stream_empty_nonce_omits_inline_swap_script",
			mode:            app.SSRStream,
			nonce:           "",
			wantSwapScript:  false,
			wantPlaceholder: true,
			wantChunkTpl:    true,
			wantChunkCSS:    true,
		},
		{
			name:            "stream_chunk_error_sanitized_template",
			mode:            app.SSRStream,
			nonce:           "nStreamErr01",
			chunkErr:        errors.New("secret-db-password-leaked"),
			wantSwapScript:  true,
			wantPlaceholder: true,
			wantErrTpl:      true,
		},
		{
			name:            "buffered_resolves_synchronously_without_stream_markers",
			mode:            app.SSRBuffered,
			nonce:           "nBufSuspense01",
			wantSwapScript:  false,
			wantPlaceholder: false,
			wantChunkTpl:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shellFlushed := make(chan struct{})
			chunkStyle := css.Style(css.Color("rebeccapurple"))

			mux := router.New()
			mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
				return h.Main(
					h.H1(h.T("Shell Header")),
					h.Suspense(
						h.Span(h.T("Loading chunk...")),
						func(sctx context.Context) h.Node {
							res := rx.NewResource(sctx, func(rctx context.Context) (string, error) {
								if tc.mode == app.SSRStream {
									select {
									case <-shellFlushed:
									case <-rctx.Done():
										return "", rctx.Err()
									}
								}
								if tc.chunkErr != nil {
									return "", tc.chunkErr
								}
								return "Streamed Payload", nil
							})
							return h.Await(res, func(_ context.Context, val rx.Read[string]) h.Node {
								return h.Div(chunkStyle, h.Text(val.Get))
							})
						},
					),
				)
			})
			a := app.New(mux)
			opts := []app.HandlerOption{
				app.WithSSRMode(tc.mode),
				fixedNonce(tc.nonce),
			}
			if tc.disableSwap {
				opts = append(opts, app.WithoutPreWasmStreamSwap())
			}
			if tc.manifestNoSwap {
				f := false
				mf := newManifestAssets(t, "stream", &f)
				opts = append(opts, app.WithAssets(mf.fsys))
			}

			// Custom writer unblocks the deferred resource immediately once the
			// streaming shell prefix is written — deterministic, zero time.Sleep.
			rec := httptest.NewRecorder()
			sw := &flushSignalWriter{
				ResponseWriter: rec,
				onFlush: func() {
					select {
					case <-shellFlushed:
					default:
						close(shellFlushed)
					}
				},
			}
			if tc.mode != app.SSRStream {
				close(shellFlushed)
			}

			a.Handler(opts...).ServeHTTP(sw, httptest.NewRequest(http.MethodGet, "/", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %v, want %v", rec.Code, http.StatusOK)
			}

			body := rec.Body.String()
			assertStrictCSPScriptsAndStyles(t, rec.Header().Get("Content-Security-Policy"), body, tc.nonce)

			hasSwap := strings.Contains(body, "__FW_DISCONNECT_STREAM_SWAP__")
			if hasSwap != tc.wantSwapScript {
				t.Errorf("has preWasmStreamSwapScript = %v, want %v\nbody:\n%s", hasSwap, tc.wantSwapScript, body)
			}
			hasPlaceholder := strings.Contains(body, `data-fw-suspense="`)
			if hasPlaceholder != tc.wantPlaceholder {
				t.Errorf("has data-fw-suspense placeholder = %v, want %v", hasPlaceholder, tc.wantPlaceholder)
			}
			hasChunk := strings.Contains(body, `<template data-fw-chunk="`)
			if hasChunk != tc.wantChunkTpl {
				t.Errorf("has <template data-fw-chunk> = %v, want %v", hasChunk, tc.wantChunkTpl)
			}
			hasErr := strings.Contains(body, `<template data-fw-err="`)
			if hasErr != tc.wantErrTpl {
				t.Errorf("has <template data-fw-err> = %v, want %v", hasErr, tc.wantErrTpl)
			}
			if tc.wantErrTpl {
				if strings.Contains(body, "secret-db-password-leaked") {
					t.Errorf("stream error template leaked internal error message")
				}
				if !strings.Contains(body, "FW-SSR-STREAM-ERR") {
					t.Errorf("stream error template missing FW-SSR-STREAM-ERR code")
				}
			}
			hasCSSChunk := strings.Contains(body, `data-fw-css-chunk="`)
			if hasCSSChunk != tc.wantChunkCSS {
				t.Errorf("has data-fw-css-chunk = %v, want %v", hasCSSChunk, tc.wantChunkCSS)
			}
			if tc.wantChunkTpl {
				chunkIdx := strings.Index(body, `<template data-fw-chunk="`)
				bodyCloseIdx := strings.LastIndex(strings.ToLower(body), "</body>")
				if bodyCloseIdx < 0 || chunkIdx >= bodyCloseIdx {
					t.Errorf("chunk template index %v must appear before </body> index %v", chunkIdx, bodyCloseIdx)
				}
			}
			if tc.mode == app.SSRBuffered && tc.chunkErr == nil && !strings.Contains(body, "Streamed Payload") {
				t.Errorf("buffered SSR missing resolved Suspense payload:\n%s", body)
			}
		})
	}
}

type flushSignalWriter struct {
	http.ResponseWriter
	onFlush func()
}

func (w *flushSignalWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
	if w.onFlush != nil {
		w.onFlush()
	}
}

func (w *flushSignalWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func TestSSRCSRFlagsPropagation(t *testing.T) {
	cases := []struct {
		name string
		mode app.SSRMode
	}{
		{name: "buffered", mode: app.SSRBuffered},
		{name: "stream", mode: app.SSRStream},
		{name: "csr", mode: app.SSRCSR},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.mode == app.SSRCSR {
			}
			mux := router.New()
			mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
				return h.P(h.T("ok"))
			})
			a := app.New(mux, app.WithFlags(flags.NewStatic(map[string]bool{"beta_ui": true}, nil)))
			rec := doGet(a.Handler(app.WithSSRMode(tc.mode), fixedNonce("flagNonce1")), "/")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %v, want %v", rec.Code, http.StatusOK)
			}
			boot := extractBootJSON(t, rec.Body.String())
			if !boot.Flags["beta_ui"] {
				t.Errorf("boot.flags[beta_ui] = %v, want %v (flags=%v)", boot.Flags["beta_ui"], true, boot.Flags)
			}
		})
	}
}

func TestComponentRenderModesSSR(t *testing.T) {
	cases := []struct {
		name       string
		mode       app.RenderMode
		id         string
		wantMode   string
		wantStatic bool
	}{
		{name: "static_server", mode: app.ModeStaticServer, id: "hero", wantMode: "static", wantStatic: true},
		{name: "interactive_server", mode: app.ModeInteractiveServer, id: "profile", wantMode: "server", wantStatic: false},
		{name: "interactive_wasm", mode: app.ModeInteractiveWasm, id: "chart", wantMode: "wasm", wantStatic: false},
		{name: "auto", mode: app.ModeAuto, id: "counter", wantMode: "auto", wantStatic: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cleaned atomic.Bool
			mux := router.New()
			mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
				return h.Main(
					app.Render(tc.mode, tc.id, func(c context.Context) h.Node {
						rx.OnCleanup(c, func() { cleaned.Store(true) })
						return h.Button(h.Data("fw-action", "act"), h.T("Go"))
					}),
				)
			})
			rec := doGet(app.New(mux).Handler(app.WithSSRMode(app.SSRBuffered), fixedNonce("rmNonce1")), "/")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %v, want %v", rec.Code, http.StatusOK)
			}
			if !cleaned.Load() {
				t.Error("rx.OnCleanup registered inside app.Render did not run after SSR completed")
			}

			body := rec.Body.String()
			assertStrictCSPScriptsAndStyles(t, rec.Header().Get("Content-Security-Policy"), body, "rmNonce1")

			var matched *htmlTag
			for _, tag := range extractTags(body, "div") {
				if m, ok := tag.attr(app.RenderModeAttr); ok {
					cp := tag
					matched = &cp
					if m != tc.wantMode {
						t.Errorf("data-fw-mode = %q, want %q", m, tc.wantMode)
					}
					break
				}
			}
			if matched == nil {
				t.Fatalf("rendered HTML missing element with %s:\n%s", app.RenderModeAttr, body)
			}
			if gotID, _ := matched.attr(app.RenderComponentAttr); gotID != tc.id {
				t.Errorf("data-fw-component = %q, want %q", gotID, tc.id)
			}
			gotStatic, hasStatic := matched.attr(app.RenderStaticAttr)
			if tc.wantStatic && (!hasStatic || gotStatic != "1") {
				t.Errorf("data-fw-static = %q (present=%v), want \"1\"", gotStatic, hasStatic)
			}
			if !tc.wantStatic && hasStatic {
				t.Errorf("unexpected data-fw-static=%q on mode %q", gotStatic, tc.wantMode)
			}
		})
	}

	t.Run("unknown_enum_value_sets_static_marker", func(t *testing.T) {
		out := app.RenderNodeSSR(context.Background(), app.Render(app.RenderMode(255), "unknown", nil), nil, nil, nil)
		if !strings.Contains(out, `data-fw-static="1"`) {
			t.Errorf("HTML %q missing data-fw-static=\"1\" for fallback static mode", out)
		}
	})

	t.Run("hostile_component_id_escaped", func(t *testing.T) {
		evilID := `x"><script>alert(1)</script>`
		out := app.RenderNodeSSR(context.Background(), app.Render(app.ModeAuto, evilID, nil), nil, nil, nil)
		if strings.Contains(out, "<script>") {
			t.Fatalf("unescaped <script> leaked from component id: %s", out)
		}
		if len(extractTags(out, "script")) != 0 {
			t.Fatalf("parsed unexpected <script> tag from component id: %s", out)
		}
	})
}

func TestSSRRedirectPersistAndHashModeGuard(t *testing.T) {
	t.Run("persist_script_escaped_in_buffered_not_csr", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
			val, _, err := rx.Persist(ctx, "greeting", rx.StringPersistCodec, func() (string, error) {
				return `</script><img src=x onerror=alert(1)>&`, nil
			})
			if err != nil {
				t.Errorf("rx.Persist error: %v", err)
			}
			return h.P(h.T(val))
		})
		a := app.New(mux)

		recBuf := doGet(a.Handler(app.WithSSRMode(app.SSRBuffered), fixedNonce("pBuf1")), "/")
		if recBuf.Code != http.StatusOK {
			t.Fatalf("buffered status = %v, want %v", recBuf.Code, http.StatusOK)
		}
		bufHTML := recBuf.Body.String()
		assertStrictCSPScriptsAndStyles(t, recBuf.Header().Get("Content-Security-Policy"), bufHTML, "pBuf1")

		var persistFound bool
		for _, sc := range extractTags(bufHTML, "script") {
			if id, _ := sc.attr("id"); id == "__fw_persist__" {
				persistFound = true
				if strings.Contains(sc.body, "</script>") || strings.Contains(sc.body, "<img") {
					t.Errorf("__fw_persist__ contains unescaped HTML breakout: %s", sc.body)
				}
			}
		}
		if !persistFound {
			t.Errorf("buffered SSR missing <script id=\"__fw_persist__\">:\n%s", bufHTML)
		}

		recCSR := doGet(a.Handler(app.WithSSRMode(app.SSRCSR), fixedNonce("pCSR1")), "/")
		if strings.Contains(recCSR.Body.String(), "__fw_persist__") {
			t.Errorf("CSR shell unexpectedly emitted __fw_persist__")
		}
	})

	t.Run("hash_mode_rejected_on_ssr", func(t *testing.T) {
		mux := router.New(router.WithHashMode())
		mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node { return h.P(h.T("hash")) })
		a := app.New(mux)

		if _, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil)); err == nil {
			t.Fatal("RenderToString err = nil, want FW-ROUTER-HASH-WITH-SSR error")
		} else if !strings.Contains(err.Error(), "FW-ROUTER-HASH-WITH-SSR") {
			t.Errorf("RenderToString err = %v, want FW-ROUTER-HASH-WITH-SSR", err)
		}
		rec := httptest.NewRecorder()
		if err := a.RenderToStream(context.Background(), rec, httptest.NewRequest(http.MethodGet, "/", nil)); err == nil {
			t.Fatal("RenderToStream err = nil, want FW-ROUTER-HASH-WITH-SSR error")
		} else if !strings.Contains(err.Error(), "FW-ROUTER-HASH-WITH-SSR") {
			t.Errorf("RenderToStream err = %v, want FW-ROUTER-HASH-WITH-SSR", err)
		}
	})
}
