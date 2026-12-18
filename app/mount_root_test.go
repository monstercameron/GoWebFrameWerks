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
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func counterComponent(ctx context.Context) h.Node {
	count := rx.New(0)
	btnStyle := css.Style(css.Padding("8px"))
	return h.Div(
		head.Title("Counter App"),
		h.H1(h.T("Counter")),
		h.Span(h.TestID("count"), h.BindInt(count.Get)),
		h.Button(btnStyle, h.Click(func() {
			count.Update(func(v int) int { return v + 1 })
		}), h.T("Increment")),
	)
}

func TestNewRootSSRAndHandler(t *testing.T) {
	a := NewRoot(
		counterComponent,
		WithGlobalCSS(css.RootVars(css.VarDecl{Name: "--accent", Value: "#111"})),
		WithI18n(i18n.Config{DefaultLocale: "es", Supported: []string{"es", "en"}}),
		WithBuildHash("root-123"),
	)
	if a == nil {
		t.Fatal("NewRoot returned nil")
	}
	if a.Mux() == nil {
		t.Fatal("NewRoot App.Mux() returned nil")
	}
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
				`<title>Counter App</title>`,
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

func TestMountAndNewRootEdgeCases(t *testing.T) {
	if err := Mount("#app", counterComponent); err != nil {
		t.Fatalf("Mount(counterComponent) got %v, want nil on native", err)
	}
	if err := Mount("#app", nil); err != nil {
		t.Fatalf("Mount(nil) got %v, want nil on native", err)
	}

	reg := rpc.NewRegistry()
	aWithOpts := NewRoot(
		func(context.Context) view.Node { return nil },
		WithRPC(reg),
		WithDocument(func(_ context.Context, s DocumentSlots) h.Node {
			return h.Html(h.Body(h.Attr("data-custom-doc", "1"), s.Body))
		}),
	)
	if aWithOpts.RPCRegistry() != reg {
		t.Fatal("NewRoot did not apply WithRPC option")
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

	aNilRoot := NewRoot(nil)
	resNil, err := aNilRoot.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatalf("RenderToString(nil root) error: %v", err)
	}
	if resNil.Status != http.StatusOK {
		t.Fatalf("got status %d, want %d", resNil.Status, http.StatusOK)
	}
}
