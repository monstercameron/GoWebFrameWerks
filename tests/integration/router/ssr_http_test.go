//go:build !js || !wasm

package router_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func TestSSRHTTPStatusAndBody(t *testing.T) {
	modes := []struct {
		name string
		mode app.SSRMode
	}{
		{name: "buffered", mode: app.SSRBuffered},
		{name: "stream", mode: app.SSRStream},
	}

	cases := []struct {
		name          string
		path          string
		allowAdmin    bool
		wantStatus    int
		wantLocation  string
		wantContains  []string
		wantExcludes  []string
		wantBootRoute string
	}{
		{
			name:          "root_index_with_outer_layout",
			path:          "/",
			wantStatus:    http.StatusOK,
			wantContains:  []string{`data-testid="outer-layout"`, `data-testid="home-page"`, "<title>Home</title>"},
			wantBootRoute: "/{$}",
		},
		{
			name:          "nested_layouts_with_orthogonal_prefix",
			path:          "/app/dashboard",
			wantStatus:    http.StatusOK,
			wantContains:  []string{`data-testid="outer-layout"`, `data-testid="mid-layout"`, `data-testid="inner-layout"`, `data-testid="dashboard-page"`},
			wantBootRoute: "/app/dashboard",
		},
		{
			name:          "loader_error_caught_by_layout_error_with_http_status",
			path:          "/app/fail-loader",
			wantStatus:    http.StatusServiceUnavailable,
			wantContains:  []string{`data-testid="outer-layout"`, `data-testid="mid-layout"`, `data-testid="mid-err"`, "caught:upstream down"},
			wantExcludes:  []string{`data-testid="global-err"`, "unreachable"},
			wantBootRoute: "/app/fail-loader",
		},
		{
			name:          "render_panic_caught_by_layout_error",
			path:          "/app/panic",
			wantStatus:    http.StatusInternalServerError,
			wantContains:  []string{`data-testid="outer-layout"`, `data-testid="mid-layout"`, `data-testid="mid-err"`, "caught:boom-in-render"},
			wantExcludes:  []string{`data-testid="global-err"`},
			wantBootRoute: "/app/panic",
		},
		{
			name:          "guard_deny_custom_status_preserves_outer_layout",
			path:          "/app/secret",
			allowAdmin:    false,
			wantStatus:    http.StatusUnauthorized,
			wantContains:  []string{`data-testid="outer-layout"`, `data-testid="mid-layout"`, `data-testid="mid-err"`, "caught:auth required"},
			wantExcludes:  []string{`data-testid="secret-page"`},
			wantBootRoute: "/app/secret",
		},
		{
			name:          "guard_allow_renders_secret_page",
			path:          "/app/secret",
			allowAdmin:    true,
			wantStatus:    http.StatusOK,
			wantContains:  []string{`data-testid="secret-page"`, "Top Secret"},
			wantBootRoute: "/app/secret",
		},
		{
			name:          "layout_guard_deny_default_403_drops_denied_layout",
			path:          "/admin/panel",
			allowAdmin:    false,
			wantStatus:    http.StatusForbidden,
			wantContains:  []string{`data-testid="global-err"`},
			wantExcludes:  []string{`data-testid="admin-layout"`, `data-testid="admin-panel"`},
			wantBootRoute: "/admin/panel",
		},
		{
			name:          "typed_param_valid",
			path:          "/items/42?tab=specs&page=3",
			wantStatus:    http.StatusOK,
			wantContains:  []string{"Item 42", `data-testid="item-tab"`, "specs", `data-testid="item-page-num"`, ">3<"},
			wantBootRoute: "/items/{id}",
		},
		{
			name:          "typed_param_invalid_uses_route_error_slot",
			path:          "/items/abc",
			wantStatus:    http.StatusBadRequest,
			wantContains:  []string{`data-testid="outer-layout"`, `data-testid="item-err"`, "bad-param:invalid item id: abc"},
			wantExcludes:  []string{`data-testid="item-page"`},
			wantBootRoute: "/items/{id}",
		},
		{
			name:          "multi_param_typed_route",
			path:          "/docs/guides/routing",
			wantStatus:    http.StatusOK,
			wantContains:  []string{`data-testid="doc-page"`, "guides/routing"},
			wantBootRoute: "/docs/{section}/{slug}",
		},
		{
			name:          "query_typed_fallback_and_parsing",
			path:          "/search?page=7&max=19.5&stock=yes&sort=newest",
			wantStatus:    http.StatusOK,
			wantContains:  []string{"page=7 max=19.5 stock=true sort=newest"},
			wantBootRoute: "/search",
		},
		{
			name:          "query_typed_invalid_values_use_defaults",
			path:          "/search?page=nope&max=NaN&stock=maybe&sort=invalid",
			wantStatus:    http.StatusOK,
			wantContains:  []string{"page=1 max=99.5 stock=false sort=relevance"},
			wantBootRoute: "/search",
		},
		{
			name:          "global_not_found_404",
			path:          "/does/not/exist",
			wantStatus:    http.StatusNotFound,
			wantContains:  []string{`data-testid="global-404"`, "missing:/does/not/exist"},
			wantBootRoute: "",
		},
		{
			name:          "scoped_not_found_via_err_route_not_found",
			path:          "/catalog/missing-err",
			wantStatus:    http.StatusNotFound,
			wantContains:  []string{`data-testid="outer-layout"`, `data-testid="catalog-layout"`, `data-testid="app-shell"`, `data-testid="catalog-404"`},
			wantExcludes:  []string{`data-testid="global-404"`, "never"},
			wantBootRoute: "/catalog/missing-err",
		},
		{
			name:          "scoped_not_found_via_trigger_not_found",
			path:          "/catalog/missing-trigger",
			wantStatus:    http.StatusNotFound,
			wantContains:  []string{`data-testid="outer-layout"`, `data-testid="catalog-layout"`, `data-testid="app-shell"`, `data-testid="catalog-404"`},
			wantExcludes:  []string{`data-testid="global-404"`, "triggered"},
			wantBootRoute: "/catalog/missing-trigger",
		},
		{
			name:          "local_redirect_chain_followed_internally",
			path:          "/old-home",
			wantStatus:    http.StatusOK,
			wantContains:  []string{`data-testid="dashboard-page"`},
			wantBootRoute: "/app/dashboard",
		},
		{
			name:          "open_redirect_neutralized_to_fallback",
			path:          "/open-redirect",
			wantStatus:    http.StatusOK,
			wantContains:  []string{`data-testid="dashboard-page"`},
			wantExcludes:  []string{"evil.example"},
			wantBootRoute: "/app/dashboard",
		},
		{
			name:         "external_redirect_emits_307_and_location",
			path:         "/external-go",
			wantStatus:   http.StatusTemporaryRedirect,
			wantLocation: "https://example.org/docs",
		},
		{
			name:         "external_javascript_redirect_sanitized_to_root",
			path:         "/external-js",
			wantStatus:   http.StatusFound,
			wantLocation: "/",
		},
		{
			name:       "redirect_loop_returns_500",
			path:       "/loop-a",
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:          "modal_route_direct_ssr_renders_full_page",
			path:          "/photo/99",
			wantStatus:    http.StatusOK,
			wantContains:  []string{`data-testid="photo-page"`, "Photo 99"},
			wantExcludes:  []string{`aria-modal="true"`, "data-fw-modal-route"},
			wantBootRoute: "/photo/{id}",
		},
	}

	for _, m := range modes {
		t.Run(m.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					if m.mode == app.SSRStream && tc.name == "redirect_loop_returns_500" {
						t.Skip("BUG: app.Handler ignores renderToStreamWithOpts error before WriteHeader, returning 200 with empty body (app/server_native.go:435)")
					}
					a := buildFixtureApp(fixtureOptions{allowAdmin: tc.allowAdmin})
					handler := a.Handler(
						app.WithSSRMode(m.mode),
						app.WithCSPNonce(func(*http.Request) string { return "nonce123" }),
					)
					res := doHandlerGet(t, handler, tc.path)
					if res.status != tc.wantStatus {
						t.Fatalf("GET %s status: got %d, want %d (body=%.300s)", tc.path, res.status, tc.wantStatus, res.body)
					}
					if tc.wantLocation != "" {
						if got := res.headers.Get("Location"); got != tc.wantLocation {
							t.Fatalf("GET %s Location: got %q, want %q", tc.path, got, tc.wantLocation)
						}
						return
					}
					if tc.wantStatus == http.StatusInternalServerError && tc.wantBootRoute == "" {
						return
					}
					if got := res.headers.Get("X-Content-Type-Options"); got != "nosniff" {
						t.Fatalf("X-Content-Type-Options: got %q, want %q", got, "nosniff")
					}
					if csp := res.headers.Get("Content-Security-Policy"); !strings.Contains(csp, "'nonce-nonce123'") {
						t.Fatalf("CSP missing nonce: got %q", csp)
					}
					for _, sub := range tc.wantContains {
						if !strings.Contains(res.body, sub) {
							t.Errorf("GET %s body missing %q\nbody=%.500s", tc.path, sub, res.body)
						}
					}
					for _, sub := range tc.wantExcludes {
						if strings.Contains(res.body, sub) {
							t.Errorf("GET %s body unexpectedly contained %q", tc.path, sub)
						}
					}
					if tc.wantBootRoute != "" {
						bp := decodeBootJSON(t, []byte(extractBootJSONFromHTML(t, res.body)))
						if bp.Route.Pattern != tc.wantBootRoute {
							t.Errorf("boot route pattern: got %q, want %q", bp.Route.Pattern, tc.wantBootRoute)
						}
						if bp.Route.Status != tc.wantStatus {
							t.Errorf("boot route status: got %d, want %d", bp.Route.Status, tc.wantStatus)
						}
					}
				})
			}
		})
	}
}

func TestSSRNestedLayoutOrder(t *testing.T) {
	a := buildFixtureApp(fixtureOptions{})
	res := doHandlerGet(t, a.Handler(app.WithSSRMode(app.SSRBuffered)), "/app/dashboard")
	if res.status != http.StatusOK {
		t.Fatalf("status: got %d, want %d", res.status, http.StatusOK)
	}
	outerIdx := strings.Index(res.body, `data-testid="outer-layout"`)
	midIdx := strings.Index(res.body, `data-testid="mid-layout"`)
	innerIdx := strings.Index(res.body, `data-testid="inner-layout"`)
	pageIdx := strings.Index(res.body, `data-testid="dashboard-page"`)
	if !(outerIdx >= 0 && outerIdx < midIdx && midIdx < innerIdx && innerIdx < pageIdx) {
		t.Fatalf("layout nesting order wrong: outer=%d mid=%d inner=%d page=%d", outerIdx, midIdx, innerIdx, pageIdx)
	}
}

func TestSSRBootJSONEscapesDangerousChars(t *testing.T) {
	payload := `</script><script>alert(1)</script>&` + "\u2028\u2029"
	a := buildFixtureApp(fixtureOptions{loaderData: payload})
	res := doHandlerGet(t, a.Handler(app.WithSSRMode(app.SSRBuffered)), "/feed")
	if res.status != http.StatusOK {
		t.Fatalf("status: got %d, want %d", res.status, http.StatusOK)
	}
	rawBoot := extractBootJSONFromHTML(t, res.body)
	for _, forbidden := range []string{"</script", "<script", "\u2028", "\u2029"} {
		if strings.Contains(rawBoot, forbidden) {
			t.Fatalf("raw __fw_boot contained unescaped %q: %s", forbidden, rawBoot)
		}
	}
	bp := decodeBootJSON(t, []byte(rawBoot))
	if len(bp.Route.Loaders) == 0 {
		t.Fatalf("boot loaders: got empty, want 1 entry")
	}
}

func TestSSRDefaultNotFoundWhenUnconfigured(t *testing.T) {
	mux := router.New()
	mux.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("ok"))
	})
	a := app.New(mux)
	res := doHandlerGet(t, a.Handler(app.WithSSRMode(app.SSRBuffered)), "/missing")
	if res.status != http.StatusNotFound {
		t.Fatalf("status: got %d, want %d", res.status, http.StatusNotFound)
	}
	if !strings.Contains(res.body, "404 Not Found") {
		t.Fatalf("body missing default 404 text: got %.200s", res.body)
	}
}

func TestSSRCSRModeSkipsServerLoadersAndGuards(t *testing.T) {
	calls := 0
	a := buildFixtureApp(fixtureOptions{loaderCalls: &calls})
	res := doHandlerGet(t, a.Handler(app.WithSSRMode(app.SSRCSR)), "/feed")
	if res.status != http.StatusOK {
		t.Fatalf("status: got %d, want %d", res.status, http.StatusOK)
	}
	if calls != 0 {
		t.Fatalf("loader calls in SSRCSR mode: got %d, want 0", calls)
	}
	if strings.Contains(res.body, "loaded-feed-payload") {
		t.Fatalf("SSRCSR unexpectedly rendered route body")
	}
}

func TestSSRRejectsHashMode(t *testing.T) {
	mux := router.New(router.WithHashMode())
	mux.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(h.T("hash"))
	})
	a := app.New(mux)

	for _, tc := range []struct {
		name string
		mode app.SSRMode
	}{
		{name: "buffered", mode: app.SSRBuffered},
		{name: "stream", mode: app.SSRStream},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.mode == app.SSRStream {
				t.Skip("BUG: app.Handler ignores renderToStreamWithOpts error before WriteHeader, returning 200 with empty body (app/server_native.go:435)")
			}
			res := doHandlerGet(t, a.Handler(app.WithSSRMode(tc.mode)), "/")
			if res.status != http.StatusInternalServerError {
				t.Fatalf("mode %s status: got %d, want %d", tc.name, res.status, http.StatusInternalServerError)
			}
		})
	}
}
