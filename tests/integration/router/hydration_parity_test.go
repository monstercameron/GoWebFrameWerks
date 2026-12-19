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
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestSSRHydrationParityAllRoutes(t *testing.T) {
	cases := []struct {
		name           string
		path           string
		allowAdmin     bool
		wantStatus     int
		wantTitle      string
		wantTestID     string
		wantText       string
		wantAbsentIDs  []string
		wantPresentIDs []string
	}{
		{
			name:       "home_index",
			path:       "/",
			wantStatus: http.StatusOK,
			wantTitle:  "Home",
			wantTestID: "home-page",
			wantText:   "Home Page",
		},
		{
			name:           "nested_dashboard",
			path:           "/app/dashboard",
			wantStatus:     http.StatusOK,
			wantTitle:      "Dashboard",
			wantTestID:     "dashboard-page",
			wantText:       "Dashboard",
			wantPresentIDs: []string{"outer-layout", "mid-layout", "inner-layout"},
		},
		{
			name:           "guarded_deny_layout_error",
			path:           "/app/secret",
			allowAdmin:     false,
			wantStatus:     http.StatusUnauthorized,
			wantTestID:     "mid-err",
			wantText:       "caught:auth required",
			wantPresentIDs: []string{"outer-layout", "mid-layout"},
			wantAbsentIDs:  []string{"secret-page"},
		},
		{
			name:       "guarded_allow_secret",
			path:       "/app/secret",
			allowAdmin: true,
			wantStatus: http.StatusOK,
			wantTestID: "secret-page",
			wantText:   "Top Secret",
		},
		{
			name:          "layout_guard_deny_global_err",
			path:          "/admin/panel",
			allowAdmin:    false,
			wantStatus:    http.StatusForbidden,
			wantTestID:    "global-err",
			wantText:      "Global Error",
			wantAbsentIDs: []string{"admin-layout", "admin-panel"},
		},
		{
			name:       "loader_error_layout_boundary",
			path:       "/app/fail-loader",
			wantStatus: http.StatusServiceUnavailable,
			wantTestID: "mid-err",
			wantText:   "caught:upstream down",
		},
		{
			name:       "render_panic_layout_boundary",
			path:       "/app/panic",
			wantStatus: http.StatusInternalServerError,
			wantTestID: "mid-err",
			wantText:   "caught:boom-in-render",
		},
		{
			name:       "typed_param_valid",
			path:       "/items/17?tab=reviews&page=4",
			wantStatus: http.StatusOK,
			wantTitle:  "Item 17",
			wantTestID: "item-page",
			wantText:   "Item 17",
		},
		{
			name:       "typed_param_invalid_error_slot",
			path:       "/items/not-a-number",
			wantStatus: http.StatusBadRequest,
			wantTestID: "item-err",
			wantText:   "bad-param:invalid item id: not-a-number",
		},
		{
			name:       "multi_param_typed_route",
			path:       "/docs/api/router",
			wantStatus: http.StatusOK,
			wantTestID: "doc-page",
			wantText:   "api/router",
		},
		{
			name:       "query_typed_search",
			path:       "/search?page=2&max=45.0&stock=true&sort=price",
			wantStatus: http.StatusOK,
			wantTestID: "search-summary",
			wantText:   "page=2 max=45.0 stock=true sort=price",
		},
		{
			name:       "loaded_feed_route",
			path:       "/feed",
			wantStatus: http.StatusOK,
			wantTestID: "feed-val",
			wantText:   "loaded-feed-payload",
		},
		{
			name:       "scoped_not_found_err",
			path:       "/catalog/missing-err",
			wantStatus: http.StatusNotFound,
			wantTestID: "catalog-404",
			wantText:   "Catalog Missing",
		},
		{
			name:       "scoped_not_found_trigger",
			path:       "/catalog/missing-trigger",
			wantStatus: http.StatusNotFound,
			wantTestID: "catalog-404",
			wantText:   "Catalog Missing",
		},
		{
			name:       "catalog_ok_with_app_shell",
			path:       "/catalog/ok",
			wantStatus: http.StatusOK,
			wantTestID: "catalog-ok",
			wantText:   "Catalog OK",
		},
		{
			name:       "global_not_found",
			path:       "/no/such/page",
			wantStatus: http.StatusNotFound,
			wantTestID: "global-404",
			wantText:   "missing:/no/such/page",
		},
		{
			name:       "local_redirect_target",
			path:       "/old-home",
			wantStatus: http.StatusOK,
			wantTitle:  "Dashboard",
			wantTestID: "dashboard-page",
			wantText:   "Dashboard",
		},
		{
			name:       "board_control_flow_if_and_for",
			path:       "/board",
			wantStatus: http.StatusOK,
			wantTestID: "board-banner",
			wantText:   "Active",
		},
		{
			name:       "modal_route_direct_visit",
			path:       "/photo/7",
			wantStatus: http.StatusOK,
			wantTestID: "photo-page",
			wantText:   "Photo 7",
		},
		{
			name:       "keep_alive_route",
			path:       "/cached/one",
			wantStatus: http.StatusOK,
			wantTestID: "cached-one",
			wantText:   "Cached One",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := buildFixtureApp(fixtureOptions{allowAdmin: tc.allowAdmin})
			env := newTestEnv(t, testkit.WithApp(a), testkit.InitialURL(tc.path))

			ssr := env.RenderSSR(tc.path)
			if ssr.Status != tc.wantStatus {
				t.Fatalf("SSR status: got %d, want %d", ssr.Status, tc.wantStatus)
			}
			if tc.wantTitle != "" && ssr.Title != tc.wantTitle {
				t.Fatalf("SSR title: got %q, want %q", ssr.Title, tc.wantTitle)
			}
			if !strings.Contains(ssr.HTML, tc.wantText) {
				t.Fatalf("SSR HTML missing %q", tc.wantText)
			}

			dom := env.HydrateSSR(tc.path)
			el := dom.ByTestID(tc.wantTestID)
			if !el.Exists() {
				t.Fatalf("hydrated DOM missing data-testid=%q\nDOM=%s", tc.wantTestID, dom.HTML())
			}
			if got := el.Text(); !strings.Contains(got, tc.wantText) {
				t.Fatalf("hydrated %s text: got %q, want substring %q", tc.wantTestID, got, tc.wantText)
			}
			if tc.wantTitle != "" && dom.Title() != tc.wantTitle {
				t.Fatalf("hydrated title: got %q, want %q", dom.Title(), tc.wantTitle)
			}
			for _, id := range tc.wantPresentIDs {
				if !dom.ByTestID(id).Exists() {
					t.Errorf("hydrated DOM missing expected data-testid=%q", id)
				}
			}
			for _, id := range tc.wantAbsentIDs {
				if dom.ByTestID(id).Exists() {
					t.Errorf("hydrated DOM unexpectedly contained data-testid=%q", id)
				}
			}
		})
	}
}

func TestHydrationReusesSSRLoaderBootData(t *testing.T) {
	t.Skip("BUG: testkit.hydrateSSR sets SetBootData without SetCodec so router.Loaded re-runs the loader on hydration (testkit/hydrate.go:237)")

	calls := 0
	a := buildFixtureApp(fixtureOptions{loaderCalls: &calls, loaderData: "boot-only-value"})
	env := newTestEnv(t, testkit.WithApp(a), testkit.InitialURL("/feed"))

	dom := env.HydrateSSR("/feed")
	if got := dom.ByTestID("feed-val").Text(); got != "boot-only-value" {
		t.Fatalf("feed text: got %q, want %q", got, "boot-only-value")
	}
	if calls != 1 {
		t.Fatalf("loader calls across SSR+hydrate: got %d, want 1", calls)
	}
}

func TestHydrationMismatchRecoveryOnMutatedSSR(t *testing.T) {
	a := buildFixtureApp(fixtureOptions{})
	dom, warns := testkit.RoundTripHydrateMismatch(t, a, "/feed", func(html string) string {
		return strings.Replace(html, "loaded-feed-payload", "stale-ssr-text", 1)
	})
	if len(warns) == 0 {
		t.Fatalf("mismatch warnings: got 0, want >= 1")
	}
	if !strings.Contains(warns[0], "FW-HYDRATE-MISMATCH") {
		t.Fatalf("warning code: got %q, want FW-HYDRATE-MISMATCH", warns[0])
	}
	if got := dom.ByTestID("feed-val").Text(); got != "loaded-feed-payload" {
		t.Fatalf("recovered text: got %q, want %q", got, "loaded-feed-payload")
	}
}

func TestSSRHydrationLinkActiveState(t *testing.T) {
	mux := router.New()
	mux.Layout(func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Div(
			h.Nav(
				router.Link("/", h.Data("testid", "nav-home"), h.T("Home")),
				router.Link("/about", h.Data("testid", "nav-about"), h.T("About")),
			),
			outlet,
		)
	}, func(r *router.Mux) {
		r.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.T("Home"))
		})
		r.Handle("/about", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(h.T("About"))
		})
	})
	a := app.New(mux)

	dom := testkit.RoundTripHydrate(t, a, "/about")
	if got, ok := dom.ByTestID("nav-about").Attr("aria-current"); !ok || got != "page" {
		t.Fatalf("nav-about aria-current: got (%q, %v), want (%q, true)", got, ok, "page")
	}
	if got, ok := dom.ByTestID("nav-home").Attr("aria-current"); ok && got != "" {
		t.Fatalf("nav-home aria-current: got %q, want empty/absent", got)
	}
}
