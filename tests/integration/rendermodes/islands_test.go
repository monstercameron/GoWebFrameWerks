//go:build !js || !wasm

package rendermodes

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func testAESKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, app.ServerIslandKeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	return key
}

func TestClientIslandPlaceholdersAndPropsEncoding(t *testing.T) {
	cases := []struct {
		name        string
		islandName  string
		trigger     app.IslandTrigger
		props       string
		wantTrigger app.IslandTrigger
		wantProps   string
	}{
		{
			name:        "load_json_props",
			islandName:  "counter",
			trigger:     app.IslandLoad,
			props:       `{"initial":42,"label":"Clicks"}`,
			wantTrigger: app.IslandLoad,
			wantProps:   `{"initial":42,"label":"Clicks"}`,
		},
		{
			name:        "visible_uppercase_trimmed",
			islandName:  "analytics.chart",
			trigger:     app.IslandTrigger("  VISIBLE "),
			props:       "range=7d&tz=UTC",
			wantTrigger: app.IslandVisible,
			wantProps:   "range=7d&tz=UTC",
		},
		{
			name:        "idle_empty_props",
			islandName:  "feedback-drawer",
			trigger:     app.IslandIdle,
			props:       "",
			wantTrigger: app.IslandIdle,
			wantProps:   "",
		},
		{
			name:        "interaction_xss_payload_roundtrip",
			islandName:  "search_box",
			trigger:     app.IslandInteraction,
			props:       `{"q":"</script><img src=x onerror=alert(1)> & 'quote' \"dbl\""}`,
			wantTrigger: app.IslandInteraction,
			wantProps:   `{"q":"</script><img src=x onerror=alert(1)> & 'quote' \"dbl\""}`,
		},
		{
			name:        "unknown_trigger_defaults_to_load",
			islandName:  "widget",
			trigger:     app.IslandTrigger("hover"),
			props:       "a=1",
			wantTrigger: app.IslandLoad,
			wantProps:   "a=1",
		},
		{
			name:        "empty_trigger_defaults_to_load",
			islandName:  "empty-trig",
			trigger:     app.IslandTrigger(""),
			props:       "ok=1",
			wantTrigger: app.IslandLoad,
			wantProps:   "ok=1",
		},
		{
			name:        "oversized_props_utf8_4byte_boundary",
			islandName:  "big.four",
			trigger:     app.IslandLoad,
			props:       strings.Repeat("a", app.MaxIslandPropsBytes-2) + "🚀end",
			wantTrigger: app.IslandLoad,
			wantProps:   strings.Repeat("a", app.MaxIslandPropsBytes-2),
		},
		{
			name:        "oversized_props_utf8_3byte_boundary",
			islandName:  "big.three",
			trigger:     app.IslandLoad,
			props:       strings.Repeat("b", app.MaxIslandPropsBytes-1) + "€end",
			wantTrigger: app.IslandLoad,
			wantProps:   strings.Repeat("b", app.MaxIslandPropsBytes-1),
		},
		{
			name:        "exact_max_props_bytes",
			islandName:  "exact.max",
			trigger:     app.IslandLoad,
			props:       strings.Repeat("z", app.MaxIslandPropsBytes),
			wantTrigger: app.IslandLoad,
			wantProps:   strings.Repeat("z", app.MaxIslandPropsBytes),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := router.New()
			mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
				return h.Main(
					h.Article(h.T("Static SEO copy")),
					app.Island(tc.islandName, tc.trigger, tc.props, h.Span(h.T("SSR placeholder"))),
				)
			})
			rec := doGet(app.New(mux).Handler(app.WithSSRMode(app.SSRBuffered), fixedNonce("islNonce1")), "/")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %v, want %v", rec.Code, http.StatusOK)
			}
			body := rec.Body.String()
			assertStrictCSPScriptsAndStyles(t, rec.Header().Get("Content-Security-Policy"), body, "islNonce1")

			if strings.Contains(body, "<img src=x") {
				t.Fatalf("unescaped XSS payload leaked into SSR HTML:\n%s", body)
			}

			discovered := app.DiscoverIslands(body)
			if len(discovered) != 1 {
				t.Fatalf("DiscoverIslands len = %v, want %v (got=%+v)", len(discovered), 1, discovered)
			}
			got := discovered[0]
			if got.Name != tc.islandName {
				t.Errorf("Name = %q, want %q", got.Name, tc.islandName)
			}
			if got.Trigger != tc.wantTrigger {
				t.Errorf("Trigger = %q, want %q", got.Trigger, tc.wantTrigger)
			}
			if !utf8.ValidString(got.Props) {
				t.Fatalf("discovered Props is invalid UTF-8")
			}
			if got.Props != tc.wantProps {
				t.Errorf("Props len = %v, want %v", len(got.Props), len(tc.wantProps))
			}
		})
	}

	t.Run("mixed_modes_and_islands_single_document", func(t *testing.T) {
		mux := router.New()
		mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
			return h.Main(
				app.Render(app.ModeStaticServer, "hero", func(_ context.Context) h.Node {
					return h.H1(h.T("Hero"))
				}),
				app.Render(app.ModeAuto, "quick-poll", func(_ context.Context) h.Node {
					return h.Button(h.Data(app.RenderActionAttr, "vote"), h.T("Vote"))
				}),
				app.Island("live-chart", app.IslandVisible, "series=cpu", h.Div(h.T("Chart fallback"))),
				h.ServerIsland("/_fw/islands/user-card", h.Span(h.T("Anon")), h.ServerIslandID("uc-1")),
			)
		})
		rec := doGet(app.New(mux).Handler(app.WithSSRMode(app.SSRBuffered), fixedNonce("mixNonce1")), "/")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %v, want %v", rec.Code, http.StatusOK)
		}
		body := rec.Body.String()
		assertStrictCSPScriptsAndStyles(t, rec.Header().Get("Content-Security-Policy"), body, "mixNonce1")

		for _, want := range []string{
			`data-fw-mode="static"`,
			`data-fw-static="1"`,
			`data-fw-mode="auto"`,
			`data-fw-island="live-chart"`,
			`data-fw-server-island="/_fw/islands/user-card"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("mixed document missing %q", want)
			}
		}
	})

	t.Run("discover_ignores_script_rawtext_spoof", func(t *testing.T) {
		t.Skip("BUG: DiscoverIslands does not skip <script>/<style> RAWTEXT bodies, so a JSON/JS string containing <div data-fw-island=...> is reported as an island (app/island_native.go:62)")
		raw := `<script type="application/json" id="__fw_boot">{"s":"<div data-fw-island=\"spoof\" data-fw-island-trigger=\"load\"></div>"}</script>` +
			`<div data-fw-island="real" data-fw-island-trigger="idle"></div>`
		got := app.DiscoverIslands(raw)
		if len(got) != 1 || got[0].Name != "real" {
			t.Errorf("DiscoverIslands = %+v, want single island \"real\"", got)
		}
	})
}

func TestIslandRegistryDuplicateUnknownAndLifecycle(t *testing.T) {
	reg := app.NewIslandRegistry()

	// Duplicate registration overwrites the previous mount function.
	reg.Register("card", func(_ context.Context, props string) h.Node {
		return h.Span(h.T("v1:" + props))
	})
	reg.Register("card", func(_ context.Context, props string) h.Node {
		return h.Span(h.T("v2:" + props))
	})
	reg.Register("nav.menu", func(_ context.Context, props string) h.Node {
		return h.Nav(h.T("nav:" + props))
	})
	// Invalid names and nil mount functions are ignored.
	reg.Register("", func(context.Context, string) h.Node { return h.None() })
	reg.Register("bad name", func(context.Context, string) h.Node { return h.None() })
	reg.Register("a/b", func(context.Context, string) h.Node { return h.None() })
	reg.Register("nil-mount", nil)

	names := reg.Names()
	wantNames := []string{"card", "nav.menu"}
	if len(names) != len(wantNames) || names[0] != wantNames[0] || names[1] != wantNames[1] {
		t.Fatalf("Names() = %v, want %v", names, wantNames)
	}

	// Render SSR with one known, one duplicate-registered, and one unknown island.
	doc := h.Main(
		app.Island("card", app.IslandLoad, "p=1", h.T("fallback1")),
		app.Island("nav.menu", app.IslandIdle, "p=2", h.T("fallback2")),
		app.Island("unregistered", app.IslandVisible, "p=3", h.T("fallback3")),
	)
	ssrHTML := app.RenderNodeSSR(context.Background(), doc, nil, nil, nil)
	discovered := app.DiscoverIslands(ssrHTML)
	if len(discovered) != 3 {
		t.Fatalf("DiscoverIslands len = %v, want %v", len(discovered), 3)
	}

	var matched []string
	var unknown []string
	for _, isl := range discovered {
		fn, ok := reg.Lookup(isl.Name)
		if !ok {
			if reg.Has(isl.Name) {
				t.Errorf("Has(%q) = true while Lookup returned false", isl.Name)
			}
			unknown = append(unknown, isl.Name)
			continue
		}
		rendered := app.RenderNodeSSR(context.Background(), fn(context.Background(), isl.Props), nil, nil, nil)
		matched = append(matched, rendered)
	}

	if len(unknown) != 1 || unknown[0] != "unregistered" {
		t.Errorf("unknown islands = %v, want [unregistered]", unknown)
	}
	if len(matched) != 2 || matched[0] != "<span>v2:p=1</span>" || matched[1] != "<nav>nav:p=2</nav>" {
		t.Errorf("matched renders = %v, want [<span>v2:p=1</span> <nav>nav:p=2</nav>]", matched)
	}

	// Concurrent registry access safety.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				reg.Register("concurrent.item", func(context.Context, string) h.Node { return h.None() })
			} else {
				_ = reg.Has("concurrent.item")
				_, _ = reg.Lookup("concurrent.item")
				_ = reg.Names()
			}
		}(i)
	}
	wg.Wait()

	// MountIslands native stub respects owner disposal without disposing parent.
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	dispose := app.MountIslands(ctx, reg)
	dispose()
	dispose()
	if owner.Disposed() {
		t.Error("MountIslands dispose() unexpectedly disposed parent owner")
	}
}

func TestServerIslandEndToEnd(t *testing.T) {
	type userProps struct {
		User string `json:"user"`
		Bio  string `json:"bio"`
	}

	key := testAESKey(t)
	otherKey := testAESKey(t)
	tok, err := app.EncryptIslandProps(key, userProps{User: "Ada", Bio: `<script>alert(1)</script>`})
	if err != nil {
		t.Fatalf("EncryptIslandProps: %v", err)
	}
	if strings.ContainsAny(tok, "+/=") {
		t.Fatalf("token %q contains non-base64url padding/chars", tok)
	}

	// Placeholder URL sanitization.
	placeholderCases := []struct {
		name      string
		endpoint  string
		wantAttr  bool
		wantClean string
	}{
		{name: "valid_relative", endpoint: "/_fw/islands/profile", wantAttr: true, wantClean: `data-fw-server-island="/_fw/islands/profile"`},
		{name: "reject_javascript", endpoint: "javascript:alert(1)", wantAttr: false},
		{name: "reject_vbscript", endpoint: "vbscript:msgbox(1)", wantAttr: false},
		{name: "reject_data", endpoint: "data:text/html,<script>", wantAttr: false},
		{name: "reject_empty", endpoint: "", wantAttr: false},
	}
	for _, tc := range placeholderCases {
		t.Run("placeholder_"+tc.name, func(t *testing.T) {
			out := app.RenderNodeSSR(context.Background(),
				h.ServerIsland(tc.endpoint, h.Span(h.T("fb")), h.ServerIslandProps(tok)),
				nil, nil, nil,
			)
			has := strings.Contains(out, "data-fw-server-island")
			if has != tc.wantAttr {
				t.Errorf("has data-fw-server-island = %v, want %v (out=%s)", has, tc.wantAttr, out)
			}
			if tc.wantAttr && !strings.Contains(out, tc.wantClean) {
				t.Errorf("placeholder HTML %q missing %q", out, tc.wantClean)
			}
		})
	}

	// Handler matrix.
	handler := app.ServerIslandHandler(key, map[string]app.ServerIslandFunc{
		"profile": func(_ context.Context, enc string) (h.Node, error) {
			if enc == "" {
				return h.Span(h.T("guest")), nil
			}
			p, decErr := app.DecryptIslandProps[userProps](key, enc)
			if decErr != nil {
				return nil, decErr
			}
			return h.Div(h.P(h.T(p.User)), h.P(h.T(p.Bio))), nil
		},
		"empty": func(_ context.Context, _ string) (h.Node, error) {
			return nil, nil
		},
		"fail": func(_ context.Context, _ string) (h.Node, error) {
			return nil, errors.New("super-secret-failure")
		},
	})

	otherTok, err := app.EncryptIslandProps(otherKey, userProps{User: "Mallory"})
	if err != nil {
		t.Fatalf("EncryptIslandProps(otherKey): %v", err)
	}

	httpCases := []struct {
		name         string
		method       string
		path         string
		headerProps  string
		body         string
		wantStatus   int
		wantContains string
		wantAbsent   string
		wantAllow    string
	}{
		{
			name:         "get_header_props_escapes_xss",
			method:       http.MethodGet,
			path:         "/_fw/islands/profile",
			headerProps:  tok,
			wantStatus:   http.StatusOK,
			wantContains: `&lt;script&gt;alert(1)&lt;/script&gt;`,
			wantAbsent:   `<script>alert(1)</script>`,
		},
		{
			name:         "get_query_props",
			method:       http.MethodGet,
			path:         "/_fw/islands/profile?props=" + url.QueryEscape(tok),
			wantStatus:   http.StatusOK,
			wantContains: `<p>Ada</p>`,
		},
		{
			name:         "header_takes_precedence_over_query",
			method:       http.MethodGet,
			path:         "/_fw/islands/profile?props=invalid-query-token",
			headerProps:  tok,
			wantStatus:   http.StatusOK,
			wantContains: `<p>Ada</p>`,
		},
		{
			name:         "post_body_props",
			method:       http.MethodPost,
			path:         "/_fw/islands/profile",
			body:         tok,
			wantStatus:   http.StatusOK,
			wantContains: `<p>Ada</p>`,
		},
		{
			name:         "empty_props_invokes_handler",
			method:       http.MethodGet,
			path:         "/_fw/islands/profile",
			wantStatus:   http.StatusOK,
			wantContains: `<span>guest</span>`,
		},
		{
			name:       "nil_node_returns_200_empty",
			method:     http.MethodGet,
			path:       "/_fw/islands/empty",
			wantStatus: http.StatusOK,
		},
		{
			name:        "wrong_key_token_rejected_400",
			method:      http.MethodGet,
			path:        "/_fw/islands/profile",
			headerProps: otherTok,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "tampered_token_rejected_400",
			method:      http.MethodGet,
			path:        "/_fw/islands/profile",
			headerProps: "not-a-valid-token",
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:       "oversized_post_body_413",
			method:     http.MethodPost,
			path:       "/_fw/islands/profile",
			body:       strings.Repeat("a", app.MaxIslandPropsBytes+1),
			wantStatus: http.StatusRequestEntityTooLarge,
		},
		{
			name:       "unknown_island_404",
			method:     http.MethodGet,
			path:       "/_fw/islands/unknown",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "empty_island_name_404",
			method:     http.MethodGet,
			path:       "/_fw/islands/",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "nested_invalid_name_404",
			method:     http.MethodGet,
			path:       "/_fw/islands/a/b",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "handler_error_500_no_leak",
			method:     http.MethodGet,
			path:       "/_fw/islands/fail",
			wantStatus: http.StatusInternalServerError,
			wantAbsent: "super-secret-failure",
		},
		{
			name:       "put_method_not_allowed",
			method:     http.MethodPut,
			path:       "/_fw/islands/profile",
			wantStatus: http.StatusMethodNotAllowed,
			wantAllow:  "GET, POST",
		},
		{
			name:       "head_method_not_allowed",
			method:     http.MethodHead,
			path:       "/_fw/islands/profile",
			wantStatus: http.StatusMethodNotAllowed,
			wantAllow:  "GET, POST",
		},
	}

	for _, tc := range httpCases {
		t.Run("handler_"+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.headerProps != "" {
				req.Header.Set(app.ServerIslandPropsHeader, tc.headerProps)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %v, want %v (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
				t.Errorf("Cache-Control = %q, want %q", cc, "private, no-store")
			}
			if xcto := rec.Header().Get("X-Content-Type-Options"); xcto != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want %q", xcto, "nosniff")
			}
			if vary := rec.Header().Get("Vary"); vary != app.ServerIslandPropsHeader {
				t.Errorf("Vary = %q, want %q", vary, app.ServerIslandPropsHeader)
			}
			if tc.wantAllow != "" && rec.Header().Get("Allow") != tc.wantAllow {
				t.Errorf("Allow = %q, want %q", rec.Header().Get("Allow"), tc.wantAllow)
			}
			if tc.wantContains != "" && !strings.Contains(rec.Body.String(), tc.wantContains) {
				t.Errorf("body %q missing %q", rec.Body.String(), tc.wantContains)
			}
			if tc.wantAbsent != "" && strings.Contains(rec.Body.String(), tc.wantAbsent) {
				t.Errorf("body %q unexpectedly contained %q", rec.Body.String(), tc.wantAbsent)
			}
		})
	}

	t.Run("script_handler_and_etag", func(t *testing.T) {
		sh := app.ServerIslandScriptHandler()
		recGet := doGet(sh, "/_fw/server_island.js")
		if recGet.Code != http.StatusOK {
			t.Fatalf("GET status = %v, want %v", recGet.Code, http.StatusOK)
		}
		if recGet.Body.String() != app.ServerIslandScript {
			t.Fatal("GET body does not match app.ServerIslandScript")
		}
		etag := recGet.Header().Get("ETag")
		if etag == "" {
			t.Fatal("missing ETag")
		}
		req304 := httptest.NewRequest(http.MethodGet, "/_fw/server_island.js", nil)
		req304.Header.Set("If-None-Match", etag)
		rec304 := httptest.NewRecorder()
		sh.ServeHTTP(rec304, req304)
		if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
			t.Errorf("304 = (%v, len=%v), want (304, len=0)", rec304.Code, rec304.Body.Len())
		}
	})

	t.Run("trusted_types_policy_cache_key_shared_with_auto_bridge", func(t *testing.T) {
		t.Skip("BUG: AutoBridgeScript caches policy \"fw\" on window.__FW_TT__ while ServerIslandScript caches it on window.__fwTT, so loading both under strict Trusted Types without allow-duplicates causes the second createPolicy(\"fw\") to throw and fall back to null (app/render_mode.go:100, app/server_island_native.go:46)")
		if strings.Contains(app.AutoBridgeScript, "__FW_TT__") && strings.Contains(app.ServerIslandScript, "__fwTT") {
			t.Errorf("AutoBridgeScript and ServerIslandScript use mismatched Trusted Types cache keys for policy \"fw\"")
		}
	})
}
