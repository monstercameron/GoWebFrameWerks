//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func counterComponent(ctx context.Context) h.Node {
	count := rx.New(0)
	btnStyle := css.Style(css.Padding("8px"))
	return h.Div(
		head.Title("Counter App"),
		h.H1(h.T("Counter")),
		h.Span(h.TestID("count"), h.TextInt(count.Get)),
		h.Button(btnStyle, h.Click(func() {
			count.Update(func(v int) int { return v + 1 })
		}), h.T("Increment")),
	)
}

func TestNewWithRouterSSRAndHandler(t *testing.T) {
	mux := router.New()
	page := func(ctx context.Context, _ *router.Context) h.Node {
		return counterComponent(ctx)
	}
	mux.Handle("/", page)
	mux.NotFound(page)

	var onMountRegistered bool
	a := New(
		nil,
		WithRouter(mux),
		WithOnMount(func(context.Context) { onMountRegistered = true }),
		WithGlobalCSS(css.RootVars(css.VarDecl{Name: "--accent", Value: "#111"})),
		WithI18n(i18n.Config{DefaultLocale: "es", Supported: []string{"es", "en"}}),
		WithBuildHash("root-123"),
	)
	if a == nil {
		t.Fatal("New returned nil")
	}
	if a.Mux() != mux {
		t.Fatal("WithRouter did not attach mux to App")
	}
	if a.onMount == nil {
		t.Fatal("WithOnMount did not attach callback to App")
	}
	_ = onMountRegistered
	if a.BuildHash() != "root-123" {
		t.Fatalf("got BuildHash %q, want %q", a.BuildHash(), "root-123")
	}

	paths := []string{"/", "/nested/path"}
	for _, p := range paths {
		t.Run("RenderToString_"+p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			res, err := a.RenderToString(context.Background(), req)
			if err != nil {
				t.Fatalf("RenderToString(%s) error: %v", p, err)
			}
			if res.Status != http.StatusOK {
				t.Fatalf("got status %d, want %d", res.Status, http.StatusOK)
			}
			for _, want := range []string{
				`lang="es"`,
				`data-fw-root="app"`,
				`<title data-fw-head>Counter App</title>`,
				`Counter`,
				`Increment`,
				`--accent:#111`,
				`padding:8px`,
				`root-123`,
			} {
				if !strings.Contains(res.HTML, want) {
					t.Errorf("SSR HTML for %s missing %q:\n%s", p, want, res.HTML)
				}
			}
		})
	}

	hnd := a.Handler(WithSSRMode(SSRBuffered))
	for _, p := range paths {
		t.Run("Handler_"+p, func(t *testing.T) {
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("got HTTP status %d, want %d", rec.Code, http.StatusOK)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
				t.Fatalf("got Content-Type %q, want text/html", ct)
			}
			if csp := rec.Header().Get("Content-Security-Policy"); csp == "" {
				t.Fatal("missing Content-Security-Policy header")
			}
			body := rec.Body.String()
			if !strings.Contains(body, "Increment") || !strings.Contains(body, "Counter App") {
				t.Fatalf("Handler body for %s missing component content:\n%s", p, body)
			}
		})
	}
}

func TestMountAndOptionsEdgeCases(t *testing.T) {
	if err := Mount("#app", counterComponent); err != nil {
		t.Fatalf("Mount(counterComponent) got %v, want nil on native", err)
	}
	if err := Mount("#app", nil); err != nil {
		t.Fatalf("Mount(nil) got %v, want nil on native", err)
	}
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		return counterComponent(ctx)
	})
	if err := Mount("#app", nil, WithRouter(mux), WithOnMount(func(context.Context) {})); err != nil {
		t.Fatalf("Mount(nil, WithRouter) got %v, want nil on native", err)
	}

	reg := rpc.NewRegistry()
	nilMux := router.New()
	nilMux.Handle("/", func(context.Context, *router.Context) h.Node { return nil })
	aWithOpts := New(
		nil,
		WithRouter(nilMux),
		WithRPC(reg),
		WithDocument(func(_ context.Context, s DocumentSlots) h.Node {
			return h.Html(h.Body(h.Attr("data-custom-doc", "1"), s.Body))
		}),
	)
	if aWithOpts.RPCRegistry() != reg {
		t.Fatal("New did not apply WithRPC option")
	}

	res, err := aWithOpts.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString(nil node) error: %v", err)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("got status %d, want %d", res.Status, http.StatusOK)
	}
	if !strings.Contains(res.HTML, `data-custom-doc="1"`) {
		t.Fatalf("expected custom document output, got:\n%s", res.HTML)
	}

	aEmpty := New(nil)
	if aEmpty.Mux() == nil {
		t.Fatal("New(nil) should initialize default router.Mux")
	}
}

func TestNormalizeIndexPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "/"},
		{"/", "/"},
		{"/index.html", "/"},
		{"/sub/index.html", "/sub"},
		{"/a/b/index.html", "/a/b"},
		{"/other.html", "/other.html"},
		{"/sub", "/sub"},
	}
	for _, tc := range cases {
		if got := normalizeIndexPath(tc.in); got != tc.want {
			t.Errorf("normalizeIndexPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
