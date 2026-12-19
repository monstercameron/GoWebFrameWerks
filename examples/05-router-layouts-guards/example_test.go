//go:build !js || !wasm

package routingsample_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	routingsample "github.com/monstercameron/GoWebFrameWerks/examples/05-router-layouts-guards"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestSSRStatusCodesAndHeadMerge(t *testing.T) {
	a := routingsample.NewApp()
	if !a.Mux().ViewTransition() || !a.Mux().A11yFocus() {
		t.Fatalf("expected ViewTransition and A11yFocus to be enabled on Mux")
	}

	cases := []struct {
		name         string
		path         string
		wantStatus   int
		wantTitle    string
		wantLocation string
		wantContains []string
	}{
		{
			name:         "index_200",
			path:         "/",
			wantStatus:   http.StatusOK,
			wantTitle:    "Home | GoWebFrameWerks Router",
			wantContains: []string{`data-layout="root"`, "Router, Nested Layouts, Guards &amp; Loaders"},
		},
		{
			name:         "loaded_item_200",
			path:         "/items/42?sort=desc",
			wantStatus:   http.StatusOK,
			wantTitle:    "Item 42 | GoWebFrameWerks Router",
			wantContains: []string{`data-layout="root"`, "Item #42 (desc)", `data-item-id="42"`},
		},
		{
			name:         "admin_index_200",
			path:         "/admin?role=admin",
			wantStatus:   http.StatusOK,
			wantTitle:    "Admin Dashboard | GoWebFrameWerks Router",
			wantContains: []string{`data-layout="root"`, `data-layout="admin"`, "Admin Dashboard"},
		},
		{
			name:         "admin_users_200_deepest_title",
			path:         "/admin/users?role=admin",
			wantStatus:   http.StatusOK,
			wantTitle:    "Admin Users | GoWebFrameWerks Router",
			wantContains: []string{`data-layout="root"`, `data-layout="admin"`, "Admin Users"},
		},
		{
			name:         "admin_unauth_safe_local_redirect",
			path:         "/admin",
			wantStatus:   http.StatusOK,
			wantTitle:    "Sign In | GoWebFrameWerks Router",
			wantContains: []string{"Sign In", "Continue as Admin"},
		},
		{
			name:         "sso_external_redirect_302",
			path:         "/sso",
			wantStatus:   http.StatusFound,
			wantLocation: "https://auth.example.com/sso",
		},
		{
			name:         "admin_guest_deny_403",
			path:         "/admin?role=guest",
			wantStatus:   http.StatusForbidden,
			wantTitle:    "Access Denied",
			wantContains: []string{"403 Forbidden", "admin role required"},
		},
		{
			name:         "unknown_route_404",
			path:         "/does-not-exist",
			wantStatus:   http.StatusNotFound,
			wantTitle:    "Not Found",
			wantContains: []string{"404 Not Found", "/does-not-exist"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := testkit.RenderSSR(t, a, tc.path)
			if res.Status != tc.wantStatus {
				t.Fatalf("status: got %d, want %d (html=%s)", res.Status, tc.wantStatus, res.HTML)
			}
			if tc.wantTitle != "" && res.Title != tc.wantTitle {
				t.Errorf("title: got %q, want %q", res.Title, tc.wantTitle)
			}
			if tc.wantLocation != "" {
				if got := res.Headers.Get("Location"); got != tc.wantLocation {
					t.Errorf("Location: got %q, want %q", got, tc.wantLocation)
				}
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(res.HTML, sub) {
					t.Errorf("HTML missing %q:\n%s", sub, res.HTML)
				}
			}
		})
	}
}

func TestHTTPHandlerStatusCodes(t *testing.T) {
	hnd := routingsample.NewApp().Handler(app.WithSSRMode(app.SSRBuffered))

	cases := []struct {
		path       string
		wantStatus int
	}{
		{"/", http.StatusOK},
		{"/sso", http.StatusFound},
		{"/admin?role=guest", http.StatusForbidden},
		{"/missing", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			hnd.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != tc.wantStatus {
				t.Fatalf("GET %s: got status %d, want %d", tc.path, rec.Code, tc.wantStatus)
			}
		})
	}
}

func TestNestedLayoutWrappingAndRedirectedFlag(t *testing.T) {
	a := routingsample.NewApp()
	res := testkit.RenderSSR(t, a, "/admin/users?role=admin")
	if res.Status != http.StatusOK {
		t.Fatalf("got status %d, want 200", res.Status)
	}

	rootIdx := strings.Index(res.HTML, `data-layout="root"`)
	adminIdx := strings.Index(res.HTML, `data-layout="admin"`)
	pageIdx := strings.Index(res.HTML, "Nested /admin/users route.")
	if rootIdx < 0 || adminIdx < 0 || pageIdx < 0 {
		t.Fatalf("missing layout or page markers in HTML: %s", res.HTML)
	}
	if !(rootIdx < adminIdx && adminIdx < pageIdx) {
		t.Fatalf("unexpected nesting order: root=%d admin=%d page=%d", rootIdx, adminIdx, pageIdx)
	}

	match, err := a.Mux().Resolve(context.Background(), "/admin")
	if err != nil {
		t.Fatalf("Resolve(/admin): %v", err)
	}
	if !match.Redirected || match.Location.Path != "/login" {
		t.Fatalf("got Redirected=%v Path=%q, want true,/login", match.Redirected, match.Location.Path)
	}
}

func TestLoaderRevalidateOnQueryAndKeepAlive(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	var loads []string
	a := routingsample.NewAppWithConfig(routingsample.Config{
		OnItemLoad: func(id, sort string) {
			loads = append(loads, id+":"+sort)
		},
	})

	var commits int
	rc := a.Mux().Bind(ctx, "/items/1?sort=asc", func(_ *router.MatchResult, _ h.Node) {
		commits++
	})

	// Initial navigation runs loader once and commits once.
	rc.Navigate("/items/1?sort=asc")
	if commits != 1 || len(loads) != 1 || loads[0] != "1:asc" {
		t.Fatalf("initial: commits=%d loads=%v, want 1,[1:asc]", commits, loads)
	}

	// Unrelated query parameter does NOT trigger revalidation or remount.
	rc.SetQuery("filter", "active")
	if commits != 1 || len(loads) != 1 {
		t.Fatalf("unrelated query: commits=%d loads=%v, want 1,[1:asc]", commits, loads)
	}

	// Watched query parameter "sort" revalidates loader in place without remounting.
	rc.SetQuery("sort", "desc", router.WithReplace(), router.WithScroll(false))
	if commits != 1 || len(loads) != 2 || loads[1] != "1:desc" {
		t.Fatalf("revalidate: commits=%d loads=%v, want 1,[1:asc 1:desc]", commits, loads)
	}

	// KeepAlive preserves mounted page across route param change without extra commit.
	idSig := rx.At(rc.PathValue, "id")
	rc.Navigate("/items/2?sort=desc")
	if commits != 1 {
		t.Fatalf("KeepAlive should not remount: got commits=%d, want 1", commits)
	}
	if got := idSig(rx.Untracked()); got != "2" {
		t.Fatalf("PathValue(t, id): got %q, want 2", got)
	}
}

func TestKeepAliveItemPageUpdatesTitleAttrAndNextLink(t *testing.T) {
	a := routingsample.NewApp()
	var rc *router.Context
	var commits int

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		var rendered h.Node
		rc = a.Mux().Bind(ctx, "/items/1?sort=asc", func(_ *router.MatchResult, node h.Node) {
			commits++
			rendered = node
		})
		rc.Navigate("/items/1?sort=asc")
		return rendered
	})

	if commits != 1 {
		t.Fatalf("initial commits got %d, want 1", commits)
	}
	if got := dom.Title(); got != "Item 1 | GoWebFrameWerks Router" {
		t.Fatalf("initial title got %q, want %q", got, "Item 1 | GoWebFrameWerks Router")
	}
	if els := dom.QueryAll("[data-item-id]"); len(els) == 0 {
		t.Fatal("initial [data-item-id] element missing")
	} else if got, _ := els[0].Attr("data-item-id"); got != "1" {
		t.Fatalf("initial data-item-id got %q, want %q", got, "1")
	}
	if got, _ := dom.ByRole("link", "Next Item").Attr("href"); got != "/items/2?sort=asc" {
		t.Fatalf("initial Next Item href got %q, want %q", got, "/items/2?sort=asc")
	}

	// Click Next Item under KeepAlive: must update without remounting.
	dom.ByRole("link", "Next Item").Click()
	if commits != 1 {
		t.Fatalf("KeepAlive should not remount on Next Item click: commits=%d", commits)
	}
	if got := dom.Title(); got != "Item 2 | GoWebFrameWerks Router" {
		t.Fatalf("updated title got %q, want %q", got, "Item 2 | GoWebFrameWerks Router")
	}
	if els := dom.QueryAll("[data-item-id]"); len(els) == 0 {
		t.Fatal("updated [data-item-id] element missing")
	} else if got, _ := els[0].Attr("data-item-id"); got != "2" {
		t.Fatalf("updated data-item-id got %q, want %q", got, "2")
	}
	if got, _ := dom.ByRole("link", "Next Item").Attr("href"); got != "/items/3?sort=asc" {
		t.Fatalf("updated Next Item href got %q, want %q", got, "/items/3?sort=asc")
	}
}

func BenchmarkRouteResolve(b *testing.B) {
	mux := routingsample.NewApp().Mux()
	ctx := context.Background()
	routes := []string{
		"/",
		"/items/42?sort=desc",
		"/admin/users?role=admin",
		"/does-not-exist",
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := mux.Resolve(ctx, routes[i&3])
		if err != nil || res == nil {
			b.Fatalf("Resolve failed: res=%v err=%v", res, err)
		}
	}
}
