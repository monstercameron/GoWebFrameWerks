//go:build !js || !wasm

package rendermodes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestStaticPrerenderRouteTableToTempDir(t *testing.T) {
	var cleanedCount atomic.Int32
	heroStyle := css.Style(css.Padding("16px"))
	cache := app.NewComponentCache(32)

	mux := router.New()
	mux.Handle("/{$}", func(ctx context.Context, _ *router.Context) h.Node {
		rx.OnCleanup(ctx, func() { cleanedCount.Add(1) })
		return h.Main(
			head.Title("Home"),
			app.Render(app.ModeStaticServer, "hero", func(_ context.Context) h.Node {
				return h.Section(heroStyle, h.H1(h.T("Welcome Home")))
			}),
			app.Island("newsletter", app.IslandVisible, "list=weekly", h.P(h.T("Subscribe"))),
		)
	})
	mux.Handle("/about", func(ctx context.Context, _ *router.Context) h.Node {
		rx.OnCleanup(ctx, func() { cleanedCount.Add(1) })
		return h.Main(
			head.Title("About"),
			app.CacheComponent(ctx, "about-shell", func(_ context.Context) h.Node {
				return h.Article(
					h.H1(h.T("About Us")),
					app.CacheHole("visitor-badge", h.Span(h.T("Guest")), func(_ context.Context) h.Node {
						return h.Span(h.T("Live User"))
					}),
				)
			}, app.CachePublic(), app.CacheTags("about")),
		)
	})
	mux.Handle("/blog/{slug}", func(ctx context.Context, rc *router.Context) h.Node {
		rx.OnCleanup(ctx, func() { cleanedCount.Add(1) })
		slug := rc.PeekPathValue("slug")
		return h.Main(
			head.Title("Post: "+slug),
			h.Article(h.H1(h.T(slug))),
		)
	})
	mux.Handle("/legacy", func(_ context.Context, _ *router.Context) h.Node {
		return h.None()
	}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
		return router.SafeLocalRedirect("/about", "/", http.StatusMovedPermanently)
	}))
	mux.Handle("/external-moved", func(_ context.Context, _ *router.Context) h.Node {
		return h.None()
	}, router.WithGuard(func(_ context.Context, _ *router.Context) router.GuardResult {
		return router.ExternalRedirect("https://example.com/new-home", http.StatusMovedPermanently)
	}))
	mux.NotFound(func(ctx context.Context, _ *router.Context) h.Node {
		rx.OnCleanup(ctx, func() { cleanedCount.Add(1) })
		return h.Main(head.Title("Not Found"), h.P(h.T("404 Page")))
	})

	a := app.New(
		mux,
		app.WithBuildHash("export-v1"),
		app.WithSetup(func(ctx context.Context) context.Context {
			return app.WithComponentCache(ctx, cache)
		}),
	)

	routeTable := []struct {
		name        string
		path        string
		outRel      string
		wantStatus  int
		wantTitle   string
		wantPattern string
		wantParam   map[string]string
		wantMarkers []string
		wantRedir   string
	}{
		{
			name:        "root",
			path:        "/",
			outRel:      "index.html",
			wantStatus:  http.StatusOK,
			wantTitle:   "Home",
			wantPattern: "/{$}",
			wantMarkers: []string{
				`data-fw-mode="static"`,
				`data-fw-static="1"`,
				`data-fw-island="newsletter"`,
				`data-fw-island-trigger="visible"`,
			},
		},
		{
			name:        "about_with_ppr_hole",
			path:        "/about",
			outRel:      "about/index.html",
			wantStatus:  http.StatusOK,
			wantTitle:   "About",
			wantPattern: "/about",
			wantMarkers: []string{
				`<!--fw:ppr:hole name="visitor-badge"--><span>Guest</span><!--/fw:ppr:hole-->`,
			},
		},
		{
			name:        "blog_param_route",
			path:        "/blog/hello-world",
			outRel:      "blog/hello-world/index.html",
			wantStatus:  http.StatusOK,
			wantTitle:   "Post: hello-world",
			wantPattern: "/blog/{slug}",
			wantParam:   map[string]string{"slug": "hello-world"},
			wantMarkers: []string{`<h1>hello-world</h1>`},
		},
		{
			name:        "legacy_local_redirect_followed_internally",
			path:        "/legacy",
			outRel:      "legacy/index.html",
			wantStatus:  http.StatusOK,
			wantTitle:   "About",
			wantPattern: "/about",
			wantMarkers: []string{
				`<!--fw:ppr:hole name="visitor-badge"--><span>Guest</span><!--/fw:ppr:hole-->`,
			},
		},
		{
			name:       "external_redirect_301",
			path:       "/external-moved",
			wantStatus: http.StatusMovedPermanently,
			wantRedir:  "https://example.com/new-home",
		},
		{
			name:        "not_found_404",
			path:        "/missing-route",
			outRel:      "404.html",
			wantStatus:  http.StatusNotFound,
			wantTitle:   "Not Found",
			wantMarkers: []string{`<p>404 Page</p>`},
		},
	}

	outDir := t.TempDir()
	var expectedCleanups int32

	for _, tc := range routeTable {
		t.Run(tc.name, func(t *testing.T) {
			res, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, tc.path, nil))
			if err != nil {
				t.Fatalf("RenderToString(%q): %v", tc.path, err)
			}
			if res.Status != tc.wantStatus {
				t.Fatalf("status = %v, want %v", res.Status, tc.wantStatus)
			}
			if tc.wantRedir != "" {
				if got := res.Headers.Get("Location"); got != tc.wantRedir {
					t.Errorf("Location = %q, want %q", got, tc.wantRedir)
				}
				return
			}
			expectedCleanups++

			dest := filepath.Join(outDir, filepath.FromSlash(tc.outRel))
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(dest, []byte(res.HTML), 0o644); err != nil {
				t.Fatalf("WriteFile(%q): %v", dest, err)
			}

			raw, err := os.ReadFile(dest)
			if err != nil {
				t.Fatalf("ReadFile(%q): %v", dest, err)
			}
			htmlDoc := string(raw)
			if !strings.HasPrefix(htmlDoc, "<!DOCTYPE html>") {
				t.Errorf("exported %s missing <!DOCTYPE html>", tc.outRel)
			}

			titles := extractTags(htmlDoc, "title")
			if len(titles) != 1 || titles[0].body != tc.wantTitle {
				t.Errorf("titles = %+v, want single title %q", titles, tc.wantTitle)
			}

			boot := extractBootJSON(t, htmlDoc)
			if boot.Build != "export-v1" {
				t.Errorf("boot.build = %q, want %q", boot.Build, "export-v1")
			}
			if boot.Route.Status != tc.wantStatus {
				t.Errorf("boot.route.status = %v, want %v", boot.Route.Status, tc.wantStatus)
			}
			wantBootPath := tc.path
			if tc.name == "legacy_local_redirect_followed_internally" {
				wantBootPath = "/about"
			}
			if boot.Route.Path != wantBootPath {
				t.Errorf("boot.route.path = %q, want %q", boot.Route.Path, wantBootPath)
			}
			if tc.wantPattern != "" && boot.Route.Pattern != tc.wantPattern {
				t.Errorf("boot.route.pattern = %q, want %q", boot.Route.Pattern, tc.wantPattern)
			}
			for k, wantV := range tc.wantParam {
				if gotV := boot.Route.Params[k]; gotV != wantV {
					t.Errorf("boot.route.params[%q] = %q, want %q", k, gotV, wantV)
				}
			}
			for _, m := range tc.wantMarkers {
				if !strings.Contains(htmlDoc, m) {
					t.Errorf("exported %s missing marker %q\nhtml:\n%s", tc.outRel, m, htmlDoc)
				}
			}
		})
	}

	if got := cleanedCount.Load(); got != expectedCleanups {
		t.Errorf("owner cleanups executed = %v, want %v", got, expectedCleanups)
	}

	// Deterministic repeat export for /about hits CacheComponent and preserves PPR hole marker.
	res2, err := a.RenderToString(context.Background(), httptest.NewRequest(http.MethodGet, "/about", nil))
	if err != nil {
		t.Fatalf("second RenderToString(/about): %v", err)
	}
	firstAbout, err := os.ReadFile(filepath.Join(outDir, "about", "index.html"))
	if err != nil {
		t.Fatalf("ReadFile(about/index.html): %v", err)
	}
	if res2.HTML != string(firstAbout) {
		t.Errorf("repeat /about export was not deterministic")
	}
	if stats := cache.Stats(); stats.Hits != 2 || stats.Misses != 1 {
		t.Errorf("component cache stats = %+v, want Hits=2 Misses=1", stats)
	}

	// Hostile PPR hole name is escaped to prevent comment breakout.
	t.Run("ppr_hole_name_escaped", func(t *testing.T) {
		evilName := `x"--><script>alert(1)</script>`
		ctx := app.WithComponentCache(context.Background(), app.NewComponentCache(8))
		node := app.CacheComponent(ctx, "evil", func(_ context.Context) h.Node {
			return app.CacheHole(evilName, h.Span(h.T("fb")), nil)
		}, app.CachePublic())
		out := app.RenderNodeSSR(ctx, node, nil, nil, nil)
		if strings.Contains(out, "<script>alert(1)</script>") {
			t.Fatalf("unescaped PPR hole name broke out of HTML comment: %s", out)
		}
	})
}

func TestISRRouteTableCachingAndBypass(t *testing.T) {
	var renders atomic.Int32
	reg := app.NewISRRegistry()
	reg.Static("/pricing", func(_ context.Context, _ *http.Request) (h.Node, error) {
		n := renders.Add(1)
		return h.Div(h.Data("gen", string(rune('0'+n))), h.T("pricing")), nil
	}, app.ISRRevalidate(10*time.Minute), app.ISRTags("pricing"))

	h := reg.Handler()

	// 1. First GET -> MISS.
	r1 := doGet(h, "/pricing")
	if r1.Code != http.StatusOK || r1.Header().Get("X-FW-Cache") != "MISS" {
		t.Fatalf("first GET = (%v, %q), want (200, MISS)", r1.Code, r1.Header().Get("X-FW-Cache"))
	}

	// 2. Second GET -> HIT with identical body and no re-render.
	r2 := doGet(h, "/pricing")
	if r2.Code != http.StatusOK || r2.Header().Get("X-FW-Cache") != "HIT" {
		t.Fatalf("second GET = (%v, %q), want (200, HIT)", r2.Code, r2.Header().Get("X-FW-Cache"))
	}
	if r2.Body.String() != r1.Body.String() {
		t.Errorf("HIT body = %q, want %q", r2.Body.String(), r1.Body.String())
	}
	if got := renders.Load(); got != 1 {
		t.Errorf("render count after HIT = %v, want %v", got, 1)
	}

	// 3. Authenticated / Cookie requests bypass cache (SEC-5).
	for _, hdr := range []struct{ k, v string }{
		{"Cookie", "session=abc"},
		{"Authorization", "Bearer tok"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/pricing", nil)
		req.Header.Set(hdr.k, hdr.v)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Header().Get("X-FW-Cache"); got != "BYPASS" {
			t.Errorf("%s header X-FW-Cache = %q, want %q", hdr.k, got, "BYPASS")
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
			t.Errorf("%s header Cache-Control = %q, want %q", hdr.k, cc, "private, no-store")
		}
	}

	// 4. HEAD returns 200 HIT with empty body.
	reqHead := httptest.NewRequest(http.MethodHead, "/pricing", nil)
	recHead := httptest.NewRecorder()
	h.ServeHTTP(recHead, reqHead)
	if recHead.Code != http.StatusOK || recHead.Header().Get("X-FW-Cache") != "HIT" || recHead.Body.Len() != 0 {
		t.Errorf("HEAD = (%v, %q, len=%v), want (200, HIT, len=0)", recHead.Code, recHead.Header().Get("X-FW-Cache"), recHead.Body.Len())
	}

	// 5. Tag invalidation forces MISS on next GET.
	if removed := reg.RevalidateTag("pricing"); removed != 1 {
		t.Errorf("RevalidateTag(pricing) = %v, want %v", removed, 1)
	}
	r3 := doGet(h, "/pricing")
	if got := r3.Header().Get("X-FW-Cache"); got != "MISS" {
		t.Errorf("post-RevalidateTag X-FW-Cache = %q, want %q", got, "MISS")
	}

	// 6. Path invalidation forces MISS on next GET.
	if !reg.RevalidatePath("/pricing") {
		t.Error("RevalidatePath(/pricing) = false, want true")
	}
	r4 := doGet(h, "/pricing")
	if got := r4.Header().Get("X-FW-Cache"); got != "MISS" {
		t.Errorf("post-RevalidatePath X-FW-Cache = %q, want %q", got, "MISS")
	}
}
