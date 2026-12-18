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

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func TestAppNativeStubsAndRPCRegistry(t *testing.T) {
	a := New(nil)
	if err := a.Mount("#app"); err != nil {
		t.Fatalf("Mount got %v, want nil", err)
	}
	if err := a.MountContext(context.Background(), "#app"); err != nil {
		t.Fatalf("MountContext got %v, want nil", err)
	}
	reg := a.RPCRegistry()
	if reg == nil {
		t.Fatal("RPCRegistry() returned nil")
	}
	if a.RPCRegistry() != reg {
		t.Fatal("RPCRegistry() did not return the same cached Registry")
	}

	custom := rpc.NewRegistry()
	a2 := New(nil, WithRPC(custom))
	if a2.RPCRegistry() != custom {
		t.Fatal("RPCRegistry() did not return configured Registry")
	}
	var nilApp *App
	if nilApp.RPCRegistry() != nil {
		t.Fatal("nilApp.RPCRegistry() should be nil")
	}
}

func TestEscapeBootJSON(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"plain", `{"a":"hello"}`, `{"a":"hello"}`},
		{"script_breakout", `{"x":"</script><script>alert(1)</script>"}`, `{"x":"\u003c/script\u003e\u003cscript\u003ealert(1)\u003c/script\u003e"}`},
		{"ampersand", `{"q":"a&b"}`, `{"q":"a\u0026b"}`},
		{"line_sep", "{\"s\":\"\u2028\u2029\"}", `{"s":"\u2028\u2029"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EscapeBootJSON([]byte(tc.in))
			if got != tc.want {
				t.Fatalf("EscapeBootJSON(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRenderNodeSSR(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	s1 := css.Style(css.Color("red"))
	s2 := css.Style(css.Color("blue"), css.Padding("8px"))
	condSig := rx.New(true)
	textSig := rx.New("hello <world>")
	countSig := rx.New(42)
	valSig := rx.New("initial")
	checkedSig := rx.New(true)

	list := rx.NewKeyedList([]string{"a>b", "c&d"}, func(s string) string { return s })

	var onErrCalled atomic.Bool
	a := New(nil, WithOnError(func(_ context.Context, _ error) {
		onErrCalled.Store(true)
	}))

	sink := css.NewSink(css.RootVars(css.VarDecl{Name: "--bg", Value: "#fff"}))
	hc := head.NewCollector()
	portalSlots := map[string]*strings.Builder{
		"modal-root": {},
	}

	tree := h.Div(
		h.ID("main"),
		s1,
		s2,
		css.When(condSig.Get, css.Padding("4px")),
		css.BindPx("--gap", func(*rx.Track) float64 { return 12 }),
		css.UnsafeExternalClass("ext-cls"),
		h.BindAttr("data-state", func(*rx.Track) string { return "open" }),
		view.DynamicBoolAttr{Name: "disabled", Eval: func(view.TrackToken) bool { return true }},
		h.Href("javascript:alert(1)"),
		view.Attr{Name: "onclick", Value: "evil()", Set: true},
		head.Title("Page Title"),
		head.Meta("description", "SSR desc"),
		h.Span(h.BindText(textSig.Get), h.BindInt(countSig.Get)),
		h.RawHTML(sanitize.TrustedHTML("<b>raw</b>")),
		h.Input(h.Type("checkbox"), h.BindChecked(checkedSig)),
		h.Textarea(h.BindValue(valSig), h.BindText(textSig.Get)),
		h.Title(h.Text("Title <escaped>"), h.BindText(textSig.Get)),
		h.IfElse(condSig.Get, func(context.Context) h.Node {
			return h.P(h.Text("then"))
		}, func(context.Context) h.Node {
			return h.P(h.Text("else"))
		}),
		h.Switch(countSig.Get,
			h.Case(42, func(context.Context) h.Node { return h.P(h.Text("forty-two")) }),
			h.Default[int](func(context.Context) h.Node { return h.P(h.Text("other")) }),
		),
		h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Li(h.Text(item.Peek()))
		}),
		h.ErrorBoundary(func(err error, _ func()) h.Node {
			return h.Div(css.UnsafeExternalClass("err"), h.Text(err.Error()))
		}, func(context.Context) h.Node {
			panic("boom")
		}),
		h.Portal("#modal-root", func(context.Context) h.Node {
			return h.Div(h.ID("modal"), h.Text("Modal Content"))
		}),
		h.Br(),
		h.Fragment(h.Text("frag"), h.None()),
	)

	r := newSSRRenderer(a, sink, hc, portalSlots, false)
	var outBuf strings.Builder
	r.renderNode(ctx, &outBuf, tree)
	htmlOut := outBuf.String()

	if !strings.Contains(htmlOut, `href="about:blank"`) {
		t.Errorf("expected sanitized href=about:blank, got %s", htmlOut)
	}
	if strings.Contains(htmlOut, "onclick") || strings.Contains(htmlOut, "evil()") {
		t.Errorf("expected blocked onclick attr to be stripped, got %s", htmlOut)
	}
	if !strings.Contains(htmlOut, "hello &lt;world&gt;") {
		t.Errorf("expected escaped BindText, got %s", htmlOut)
	}
	if !strings.Contains(htmlOut, "<b>raw</b>") {
		t.Errorf("expected RawHTML output, got %s", htmlOut)
	}
	if !strings.Contains(htmlOut, "checked") {
		t.Errorf("expected checked attribute, got %s", htmlOut)
	}
	if strings.Contains(htmlOut, "<textarea><!--$") || strings.Contains(htmlOut, "<title><!--$") {
		t.Errorf("RCDATA element must not contain hydration comments: %s", htmlOut)
	}
	if !strings.Contains(htmlOut, "<!--$") || !strings.Contains(htmlOut, ":K:a%3Eb-->") {
		t.Errorf("expected scoped For markers with escaped key, got %s", htmlOut)
	}
	if !strings.Contains(htmlOut, "["+string(errcode.ConcPanic)+"] boom") {
		t.Errorf("expected ErrorBoundary fallback with PanicError, got %s", htmlOut)
	}
	if !onErrCalled.Load() {
		t.Errorf("expected app.WithOnError to be invoked on panic")
	}
	if !strings.Contains(portalSlots["modal-root"].String(), "Modal Content") {
		t.Errorf("expected Portal content in modal-root slot, got %q", portalSlots["modal-root"].String())
	}

	cssOut := sink.Render()
	if !strings.Contains(cssOut, "--gap:12px") {
		t.Errorf("expected DynamicCSSVarItem rule in sink CSS, got %s", cssOut)
	}
	if !strings.Contains(hc.RenderHTML(), "<title>Page Title</title>") {
		t.Errorf("expected head collector to capture title, got %s", hc.RenderHTML())
	}

	// Verify PortalSlotNode renders buffered portal content.
	slotHTML := RenderNodeSSR(ctx, PortalSlot("modal-root"), nil, nil, portalSlots)
	if !strings.Contains(slotHTML, `data-fw-portal-slot="modal-root"`) || !strings.Contains(slotHTML, "Modal Content") {
		t.Errorf("unexpected PortalSlot HTML: %s", slotHTML)
	}
}

func TestRenderToStringFullLifecycle(t *testing.T) {
	t.Run("hash_mode_rejected", func(t *testing.T) {
		mux := router.New(router.WithHashMode())
		a := New(mux)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		_, err := a.RenderToString(context.Background(), req)
		if code, ok := errcode.CodeOf(err); !ok || code != errcode.RouterHashWithSSR {
			t.Fatalf("got code %v (ok=%v), want %s", code, ok, errcode.RouterHashWithSSR)
		}
	})

	t.Run("redirect_and_404", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/old", func(context.Context, *router.Context) h.Node { return h.Text("old") },
			router.WithGuard(func(context.Context, *router.Context) router.GuardResult {
				return router.ExternalRedirect("https://example.com/new", http.StatusMovedPermanently)
			}))
		mux.NotFound(func(context.Context, *router.Context) h.Node {
			return h.H1(h.Text("Custom 404"))
		})
		a := New(mux)

		resRedir, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/old", nil))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resRedir.Status != http.StatusMovedPermanently || resRedir.Headers.Get("Location") != "https://example.com/new" {
			t.Fatalf("unexpected redirect result: %+v", resRedir)
		}

		res404, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/missing", nil))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res404.Status != http.StatusNotFound || !strings.Contains(res404.HTML, "Custom 404") {
			t.Fatalf("unexpected 404 result: status=%d html=%s", res404.Status, res404.HTML)
		}
	})

	t.Run("ssr_effects_deferred_i18n_flags_rpc_and_boot", func(t *testing.T) {
		reg := rpc.NewRegistry()
		greetQ := rpc.Query[string, string](reg, "greet")
		mutA := rpc.Action[string, string](reg, "mutate")
		rpc.Handle(reg, greetQ, func(ctx context.Context, name string) (string, error) {
			_ = rpc.SetCookie(ctx, &http.Cookie{Name: "sid", Value: "abc"})
			_ = rpc.ResponseHeader(ctx, "X-SSR-RPC", "1")
			return "Hello " + name, nil
		})
		rpc.Handle(reg, mutA, func(_ context.Context, s string) (string, error) { return s, nil })

		var effectRan atomic.Bool
		var actionErr error

		mux := router.New()
		mux.Handle("/users/{id}", router.Loaded(
			func(ctx context.Context, rc *router.Context) (string, error) {
				greeting, err := greetQ.Call(ctx, rc.PathValue("id"))
				if err != nil {
					return "", err
				}
				_, actionErr = mutA.Call(ctx, "x")
				return greeting, nil
			},
			func(ctx context.Context, _ *router.Context, data rx.Read[string]) h.Node {
				rx.Effect(ctx, func(context.Context, *rx.Track) {
					effectRan.Store(true)
				})
				return h.Div(
					head.Title("User </script>"),
					h.Text(data.Peek()),
				)
			},
		))

		a := New(
			mux,
			WithRPC(reg),
			WithBuildHash("b123"),
			WithI18n(i18n.Config{DefaultLocale: "en", Supported: []string{"en", "ar"}}),
			WithFlags(flags.NewStatic(map[string]bool{"dark_nav": true}, nil)),
		)

		req := httptest.NewRequest(http.MethodGet, "/users/42", nil)
		req.Header.Set("Accept-Language", "ar,en;q=0.8")
		res, err := a.RenderToString(context.Background(), req)
		if err != nil {
			t.Fatalf("RenderToString error: %v", err)
		}
		if res.Status != http.StatusOK {
			t.Fatalf("got status %d, want 200", res.Status)
		}
		if effectRan.Load() {
			t.Fatal("rx.Effect must NEVER run during SSR")
		}
		if code, ok := errcode.CodeOf(actionErr); !ok || code != errcode.RPCActionInSSR {
			t.Fatalf("expected RPCActionInSSR error, got %v", actionErr)
		}
		if res.Headers.Get("X-SSR-RPC") != "1" {
			t.Errorf("expected X-SSR-RPC header, got %v", res.Headers)
		}
		if !strings.Contains(res.Headers.Get("Set-Cookie"), "sid=abc") {
			t.Errorf("expected Set-Cookie sid=abc, got %v", res.Headers)
		}
		if !strings.Contains(res.HTML, `<html lang="ar" dir="rtl">`) {
			t.Errorf("expected rtl html attrs, got %s", res.HTML)
		}
		if !strings.Contains(res.HTML, "Hello 42") {
			t.Errorf("expected loaded content in HTML, got %s", res.HTML)
		}
		if strings.Contains(res.HTML, `id="__fw_boot">{"v":1`) && strings.Contains(res.HTML, `</script><script>`) {
			t.Errorf("unexpected unescaped </script> in HTML")
		}

		var boot bootPayload
		if err := json.Unmarshal(res.BootJSON, &boot); err != nil {
			t.Fatalf("unmarshal BootJSON: %v", err)
		}
		if boot.V != 1 || boot.Build != "b123" || boot.Locale != "ar" || !boot.Flags["dark_nav"] {
			t.Fatalf("unexpected boot payload: %+v", boot)
		}
		if boot.Route.Pattern != "/users/{id}" || boot.Route.Params["id"] != "42" {
			t.Fatalf("unexpected boot route: %+v", boot.Route)
		}
	})
}

func TestRenderToStreamSuspenseAndErrors(t *testing.T) {
	mux := router.New()
	mux.Handle("/stream", func(ctx context.Context, _ *router.Context) h.Node {
		slowRes := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(15 * time.Millisecond)
			return "Resolved Data", nil
		})
		errRes := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(10 * time.Millisecond)
			return "", errors.New("fetch failed")
		})
		asyncStyle := css.Style(css.Color("green"))
		return h.Div(
			h.Suspense(h.Span(h.Text("Loading 1...")), func(context.Context) h.Node {
				return h.Fragment(h.Await(slowRes, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.Div(asyncStyle, h.Text(v.Peek()))
				}))
			}),
			h.Suspense(h.Span(h.Text("Loading 2...")), func(context.Context) h.Node {
				return h.Await(errRes, func(_ context.Context, v rx.Read[string]) h.Node {
					return h.Text(v.Peek())
				})
			}),
		)
	})

	a := New(mux)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	_, err := a.renderToStreamWithOpts(context.Background(), rec, req, "nonce123", assetRefs{buildHash: "b1"}, 2*time.Second, true)
	if err != nil {
		t.Fatalf("renderToStreamWithOpts error: %v", err)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `data-fw-suspense="1"`) || !strings.Contains(body, "Loading 1...") {
		t.Errorf("expected suspense fallback 1 in stream, got %s", body)
	}
	if !strings.Contains(body, `<template data-fw-chunk="1">`) || !strings.Contains(body, "Resolved Data") {
		t.Errorf("expected resolved chunk 1 in stream, got %s", body)
	}
	if !strings.Contains(body, `data-fw-css-chunk="1"`) {
		t.Errorf("expected CSS chunk 1 in stream, got %s", body)
	}
	if !strings.Contains(body, `<template data-fw-err="2">`) || !strings.Contains(body, "FW-SSR-STREAM-ERR") || strings.Contains(body, "fetch failed") {
		t.Errorf("expected sanitized error template 2 in stream (no raw error leak), got %s", body)
	}
	if !strings.Contains(body, `nonce="nonce123"`) || !strings.Contains(body, "data-fw-chunk") {
		t.Errorf("expected pre-wasm swapper script with nonce, got %s", body)
	}
	if !strings.HasSuffix(body, "</body></html>") {
		t.Errorf("expected stream to end with </body></html>, got %s", body)
	}

	// Verify RenderToStream wrapper compiles & works on non-suspense route.
	mux2 := router.New()
	mux2.Handle("/", func(context.Context, *router.Context) h.Node { return h.P(h.Text("ok")) })
	a2 := New(mux2)
	rec2 := httptest.NewRecorder()
	if err := a2.RenderToStream(context.Background(), rec2, httptest.NewRequest(http.MethodGet, "/", nil)); err != nil {
		t.Fatalf("RenderToStream error: %v", err)
	}
	if !strings.Contains(rec2.Body.String(), "<p>ok</p>") {
		t.Errorf("expected <p>ok</p>, got %s", rec2.Body.String())
	}

	// Verify view.NoneNode / nil edge cases in RenderNodeSSR.
	if got := RenderNodeSSR(context.Background(), view.NoneNode{}, nil, nil, nil); got != "" {
		t.Errorf("expected empty string for NoneNode, got %q", got)
	}
}

func TestBufferedSuspenseAndAppHelpers(t *testing.T) {
	mux := router.New()
	mux.Handle("/buf", func(ctx context.Context, _ *router.Context) h.Node {
		res := rx.NewResource(ctx, func(context.Context) (string, error) {
			time.Sleep(10 * time.Millisecond)
			return "Buffered Ready", nil
		})
		return h.Suspense(h.Text("fallback"), func(context.Context) h.Node {
			return h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
				return h.Span(h.Text(v.Peek()))
			})
		})
	})

	a := New(
		mux,
		WithDocument(DefaultDocument),
		WithGlobalCSS(css.RootVars(css.VarDecl{Name: "--k", Value: "1"})),
		WithBuildHash("h99"),
	)
	if a.Mux() != mux || a.BuildHash() != "h99" {
		t.Fatalf("unexpected Mux or BuildHash: %s", a.BuildHash())
	}

	res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/buf", nil))
	if err != nil {
		t.Fatalf("RenderToString error: %v", err)
	}
	if !strings.Contains(res.HTML, "Buffered Ready") {
		t.Errorf("expected buffered suspense to resolve, got %s", res.HTML)
	}

	// Test PanicError Unwrap and app.Go panic containment.
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	errCh := make(chan error, 1)
	owner.SetErrorHandler(func(err error) bool {
		errCh <- err
		return true
	})
	cause := errors.New("inner")
	Go(ctx, func(context.Context) {
		panic(cause)
	})
	gotErr := <-errCh
	var pe *PanicError
	if !errors.As(gotErr, &pe) || !errors.Is(gotErr, cause) {
		t.Fatalf("expected *PanicError wrapping cause, got %v", gotErr)
	}
	var nilPE *PanicError
	if nilPE.Error() != "" || nilPE.Unwrap() != nil {
		t.Fatalf("expected empty Error/nil Unwrap for nil *PanicError")
	}
	if (&PanicError{Value: 123}).Error() == "" {
		t.Fatalf("expected non-empty Error for int PanicError")
	}
}
