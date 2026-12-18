//go:build !js || !wasm

package router_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
)

func extractPatternParams(pattern string) []string {
	if pattern == "" || pattern == "/" || pattern == "/{$}" {
		return nil
	}
	trimmed := strings.Trim(pattern, "/")
	if trimmed == "" {
		return nil
	}
	var params []string
	for _, seg := range strings.Split(trimmed, "/") {
		if len(seg) >= 3 && seg[0] == '{' && seg[len(seg)-1] == '}' {
			inner := seg[1 : len(seg)-1]
			if inner == "$" {
				continue
			}
			inner = strings.TrimSuffix(inner, "...")
			if inner != "" {
				params = append(params, inner)
			}
		}
	}
	return params
}

type dualMuxHarness struct {
	rMux    *router.Mux
	hMux    *http.ServeMux
	lastPat string
	lastVal map[string]string
}

func tryBuildDualMux(patterns []string) (harness *dualMuxHarness, routerErr error, httpPanic any) {
	d := &dualMuxHarness{
		rMux: router.New(),
		hMux: http.NewServeMux(),
	}

	for _, pat := range patterns {
		p := pat
		params := extractPatternParams(p)

		func() {
			defer func() {
				if r := recover(); r != nil && httpPanic == nil {
					httpPanic = r
				}
			}()
			d.hMux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
				d.lastPat = p
				if len(params) > 0 {
					vals := make(map[string]string, len(params))
					for _, k := range params {
						vals[k] = r.PathValue(k)
					}
					d.lastVal = vals
				} else {
					d.lastVal = nil
				}
				w.WriteHeader(http.StatusOK)
			})
		}()

		func() {
			defer func() {
				if r := recover(); r != nil && routerErr == nil {
					if err, ok := r.(error); ok {
						routerErr = err
					} else {
						routerErr = errcode.New(errcode.RouterConflict, "non-error panic", nil)
					}
				}
			}()
			d.rMux.Handle(p, func(_ context.Context, _ *router.Context) h.Node {
				return h.Text(p)
			})
		}()
	}

	return d, routerErr, httpPanic
}

func assertEquivalentMatch(t testing.TB, d *dualMuxHarness, reqPath string) {
	t.Helper()

	// 1. Assert router's explicit trailing-slash folding is always consistent:
	//    /foo/ must resolve to the exact same route and params as /foo.
	folded := strings.TrimRight(reqPath, "/")
	if folded == "" {
		folded = "/"
	}
	withSlash := folded
	if folded != "/" {
		withSlash = folded + "/"
	}

	resClean, err := d.rMux.Resolve(context.Background(), folded)
	if err != nil {
		t.Fatalf("rMux.Resolve(%q) unexpected err: %v", folded, err)
	}
	resSlash, err := d.rMux.Resolve(context.Background(), withSlash)
	if err != nil {
		t.Fatalf("rMux.Resolve(%q) unexpected err: %v", withSlash, err)
	}
	if resClean.NotFound != resSlash.NotFound || resClean.Location.Pattern != resSlash.Location.Pattern || !mapsEqual(resClean.Location.Params, resSlash.Location.Params) {
		t.Fatalf("trailing-slash folding mismatch for %q vs %q: clean=(notFound=%v pat=%q params=%v) slash=(notFound=%v pat=%q params=%v)",
			folded, withSlash,
			resClean.NotFound, resClean.Location.Pattern, resClean.Location.Params,
			resSlash.NotFound, resSlash.Location.Pattern, resSlash.Location.Params,
		)
	}

	// 2. Compare folded path against net/http.ServeMux (following a single
	//    trailing-slash canonicalization redirect on ServeMux when applicable,
	//    e.g. /files -> /files/ for /files/{rest...}).
	d.lastPat = ""
	d.lastVal = nil
	req := httptest.NewRequest(http.MethodGet, folded, nil)
	rec := httptest.NewRecorder()
	d.hMux.ServeHTTP(rec, req)

	if rec.Code >= 300 && rec.Code < 400 {
		loc := rec.Header().Get("Location")
		if loc == folded+"/" {
			d.lastPat = ""
			d.lastVal = nil
			req = httptest.NewRequest(http.MethodGet, loc, nil)
			rec = httptest.NewRecorder()
			d.hMux.ServeHTTP(rec, req)
		} else {
			// Skip other redirect-only normalization differences.
			return
		}
	}

	httpPattern := d.lastPat
	wantParams := d.lastVal

	if rec.Code == http.StatusNotFound || httpPattern == "" {
		if !resClean.NotFound {
			t.Fatalf("path %q: http.ServeMux returned 404, router matched %q (params=%v)", folded, resClean.Location.Pattern, resClean.Location.Params)
		}
		return
	}

	if resClean.NotFound {
		t.Fatalf("path %q: http.ServeMux matched %q, router returned NotFound", folded, httpPattern)
	}

	if resClean.Location.Pattern != httpPattern {
		t.Fatalf("path %q: pattern mismatch: router=%q, http.ServeMux=%q", folded, resClean.Location.Pattern, httpPattern)
	}

	if !mapsEqual(resClean.Location.Params, wantParams) {
		t.Fatalf("path %q (pattern %q): params mismatch: router=%v, http.ServeMux=%v", folded, httpPattern, resClean.Location.Params, wantParams)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func TestRouterVsServeMuxEquivalence(t *testing.T) {
	// Suite A: full mix of {$}, /, static, single-wildcard, nested single-wildcard, and {rest...} catch-alls.
	suiteA := []string{
		"/{$}",
		"/",
		"/about",
		"/users/{id}",
		"/users/me",
		"/users/{id}/posts",
		"/users/{id}/posts/{postID}",
		"/users/{id}/posts/latest",
		"/files/{rest...}",
		"/api/v1/health",
		"/api/{version}/status",
		"/api/v1/users/{id}/profile/{tab...}",
		"/orgs/{org}/settings",
		"/orgs/acme/settings",
		"/orgs/{org}/billing/{rest...}",
		"/docs/{section}/{page}",
		"/docs/intro",
		"/docs/intro/guide/v1/{rest...}",
	}

	// Register both in forward order and in reverse order to prove order independence.
	reversedA := make([]string, len(suiteA))
	for i := range suiteA {
		reversedA[i] = suiteA[len(suiteA)-1-i]
	}

	casesA := []struct {
		name string
		path string
	}{
		{"exact_root", "/"},
		{"static_about", "/about"},
		{"static_about_slash", "/about/"},
		{"users_static_wins_over_wildcard", "/users/me"},
		{"users_static_slash_folds", "/users/me/"},
		{"users_single_wildcard", "/users/42"},
		{"users_single_wildcard_slash", "/users/42/"},
		{"users_nested_posts", "/users/42/posts"},
		{"users_nested_post_id", "/users/42/posts/99"},
		{"users_nested_post_static_latest", "/users/42/posts/latest"},
		{"users_me_nested_post_id", "/users/me/posts/7"},
		{"users_me_nested_post_latest", "/users/me/posts/latest"},
		{"files_empty_catchall", "/files"},
		{"files_empty_catchall_slash", "/files/"},
		{"files_single_segment", "/files/readme.md"},
		{"files_deep_catchall", "/files/a/b/c/d.txt"},
		{"api_v1_health_static", "/api/v1/health"},
		{"api_v1_status_wildcard", "/api/v1/status"},
		{"api_v2_status_wildcard", "/api/v2/status"},
		{"api_v1_profile_empty_tab", "/api/v1/users/7/profile"},
		{"api_v1_profile_deep_tab", "/api/v1/users/7/profile/security/keys"},
		{"api_v2_falls_back_to_root", "/api/v2/users/7/profile"},
		{"org_settings", "/orgs/acme/settings"},
		{"org_acme_catchall", "/orgs/acme/billing/invoices"},
		{"org_acme_settings_static_wins", "/orgs/acme/settings"},
		{"org_unknown_falls_back_to_root", "/unknown/path"},
		{"docs_two_wildcards", "/docs/guides/routing"},
		{"docs_intro_exact", "/docs/intro"},
		{"docs_intro_guide_empty_catchall", "/docs/intro/guide/v1"},
		{"docs_intro_guide_single_catchall", "/docs/intro/guide/v1/getting-started"},
		{"docs_intro_guide_deep_catchall", "/docs/intro/guide/v1/part1/step2"},
		{"root_catchall_single_seg", "/robots.txt"},
		{"root_catchall_multi_seg", "/a/b/c/d"},
	}

	for _, order := range []struct {
		name     string
		patterns []string
	}{
		{"forward", suiteA},
		{"reverse", reversedA},
	} {
		harness, rErr, hPanic := tryBuildDualMux(order.patterns)
		if rErr != nil || hPanic != nil {
			t.Fatalf("%s build failed: router=%v http=%v", order.name, rErr, hPanic)
		}
		for _, tc := range casesA {
			t.Run(order.name+"_"+tc.name, func(t *testing.T) {
				assertEquivalentMatch(t, harness, tc.path)
			})
		}
	}

	// Suite B: no root catch-all (verifies 404 NotFound equivalence + multi-wildcard vs single-wildcard).
	suiteB := []string{
		"/{$}",
		"/items/new",
		"/items/{id}",
		"/items/{id}/edit",
		"/shop/{cat}/{sub}/{sku}",
		"/shop/electronics/{sub}/{sku}",
		"/catalog/electronics/laptops/{rest...}",
		"/shop/{cat}/{sub}/{sku}/reviews/{rest...}",
		"/static/{asset...}",
	}
	harnessB, rErrB, hPanicB := tryBuildDualMux(suiteB)
	if rErrB != nil || hPanicB != nil {
		t.Fatalf("suiteB build failed: router=%v http=%v", rErrB, hPanicB)
	}
	casesB := []struct {
		name string
		path string
	}{
		{"b_root_exact", "/"},
		{"b_missing_top", "/missing"},
		{"b_missing_nested", "/missing/deep/path"},
		{"b_items_root_404", "/items"},
		{"b_items_new", "/items/new"},
		{"b_items_id", "/items/123"},
		{"b_items_new_edit", "/items/new/edit"},
		{"b_items_id_edit", "/items/123/edit"},
		{"b_items_unknown_sub_404", "/items/123/delete"},
		{"b_shop_three_wildcards", "/shop/books/sci-fi/dune"},
		{"b_shop_electronics_literal_beats_wildcard", "/shop/electronics/phones/p1"},
		{"b_shop_electronics_laptops_catchall", "/catalog/electronics/laptops/x1/spec"},
		{"b_shop_electronics_laptops_empty_rest", "/catalog/electronics/laptops"},
		{"b_shop_reviews_catchall", "/shop/books/sci-fi/dune/reviews/top"},
		{"b_shop_reviews_empty_rest", "/shop/books/sci-fi/dune/reviews"},
		{"b_static_empty", "/static"},
		{"b_static_asset", "/static/css/app.css"},
	}
	for _, tc := range casesB {
		t.Run(tc.name, func(t *testing.T) {
			assertEquivalentMatch(t, harnessB, tc.path)
		})
	}

	// Conflict & equivalence parity checks against net/http.ServeMux.
	conflictPairs := []struct {
		name         string
		p1, p2       string
		wantConflict bool
	}{
		{"wildcard_vs_literal_cross", "/{a}/bar", "/foo/{b}", true},
		{"org_vs_users_cross", "/{org}/settings", "/users/{id}", true},
		{"equiv_wildcards", "/users/{id}", "/users/{userID}", true},
		{"equiv_root_catchall", "/", "/{rest...}", true},
		{"equiv_exact_root", "/{$}", "/{$}", true},
		{"nonconflict_literal_vs_wildcard", "/users/me", "/users/{id}", false},
		{"nonconflict_exact_vs_catchall_root", "/{$}", "/", false},
		{"nonconflict_static_vs_catchall", "/users", "/users/{rest...}", false},
		{"nonconflict_specific_depth", "/a/{b}/c", "/a/{b}/{c}/{d}", false},
		{"conflict_wildcard_second_vs_catchall", "/a/{b}/c", "/a/x/{rest...}", true},
	}
	for _, cp := range conflictPairs {
		t.Run("conflict_"+cp.name, func(t *testing.T) {
			_, rErr, hPanic := tryBuildDualMux([]string{cp.p1, cp.p2})
			gotRouterConflict := rErr != nil
			gotHTTPConflict := hPanic != nil
			if gotRouterConflict != cp.wantConflict || gotHTTPConflict != cp.wantConflict {
				t.Fatalf("pair (%q, %q): routerConflict=%v httpConflict=%v, want %v (rErr=%v hPanic=%v)",
					cp.p1, cp.p2, gotRouterConflict, gotHTTPConflict, cp.wantConflict, rErr, hPanic)
			}
			if rErr != nil {
				if code, ok := errcode.CodeOf(rErr); !ok || code != errcode.RouterConflict {
					t.Fatalf("expected RouterConflict code, got %q (%v)", code, rErr)
				}
			}
		})
	}
}

func sanitizeFuzzSegs(raw string) []string {
	parts := strings.Split(raw, "/")
	var segs []string
	for _, part := range parts {
		var b strings.Builder
		for i := 0; i < len(part); i++ {
			c := part[i]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
				b.WriteByte(c)
			}
		}
		s := b.String()
		if s == "" || s == "." || s == ".." {
			continue
		}
		segs = append(segs, s)
		if len(segs) >= 5 {
			break
		}
	}
	return segs
}

func buildDynamicPattern(raw string) string {
	segs := sanitizeFuzzSegs(raw)
	if len(segs) == 0 {
		return "/{$}"
	}
	var b strings.Builder
	seen := make(map[string]bool)
	for i, s := range segs {
		b.WriteByte('/')
		switch s[0] % 4 {
		case 0:
			// Parameter segment.
			name := "p" + string(rune('0'+i))
			if seen[name] {
				b.WriteString(s)
				continue
			}
			seen[name] = true
			b.WriteByte('{')
			b.WriteString(name)
			if i == len(segs)-1 && len(s)%2 == 1 {
				b.WriteString("...")
			}
			b.WriteByte('}')
		default:
			b.WriteString(s)
		}
	}
	return b.String()
}

func FuzzRouterVsServeMux(f *testing.F) {
	f.Add(uint8(0), "dyn/x", "/users/me")
	f.Add(uint8(0), "dyn/a/b", "/users/42/posts/99")
	f.Add(uint8(0), "files/a", "/files/a/b/c")
	f.Add(uint8(1), "docs/a", "/docs/intro/start")
	f.Add(uint8(1), "shop/a", "/shop/electronics/tv")
	f.Add(uint8(2), "a/b", "/")
	f.Add(uint8(3), "items/a", "/items/new/edit")

	suites := [][]string{
		{
			"/{$}",
			"/",
			"/users/{id}",
			"/users/me",
			"/users/{id}/posts/{postID}",
			"/files/{rest...}",
			"/api/v1/health",
			"/api/{version}/status",
		},
		{
			"/{$}",
			"/docs/{section}/{page}",
			"/docs/intro/{rest...}",
			"/shop/{cat}/{sub}/{sku}",
			"/shop/electronics/{rest...}",
			"/static/{asset...}",
		},
		{
			"/",
			"/items/new",
			"/items/{id}",
			"/items/{id}/edit",
			"/{org}/settings",
		},
		{
			"/{$}",
			"/a/b/c",
			"/a/{x}/d",
			"/a/{rest...}",
			"/items/{id}/edit",
		},
	}

	f.Fuzz(func(t *testing.T, suiteIdx uint8, extraRaw, pathRaw string) {
		base := suites[int(suiteIdx)%len(suites)]
		patterns := append([]string(nil), base...)
		if extraPat := buildDynamicPattern(extraRaw); extraPat != "" {
			patterns = append(patterns, extraPat)
		}

		harness, rErr, hPanic := tryBuildDualMux(patterns)
		if hPanic != nil && rErr == nil {
			t.Fatalf("http.ServeMux panicked (%v) on %v, but router accepted it", hPanic, patterns)
		}
		if rErr != nil {
			// Router also rejects trailing-slash-folded multi-vs-single overlaps
			// (e.g. /{a}/b vs /x/b/{c...}); skip when either router rejects.
			return
		}

		segs := sanitizeFuzzSegs(pathRaw)
		reqPath := "/"
		if len(segs) > 0 {
			reqPath = "/" + strings.Join(segs, "/")
		}
		assertEquivalentMatch(t, harness, reqPath)
	})
}
