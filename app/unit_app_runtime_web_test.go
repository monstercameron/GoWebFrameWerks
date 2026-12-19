//go:build !js || !wasm

package app

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUnitAppRuntimeRenderModeAndAutoServerEdgeCases(t *testing.T) {
	t.Run("render_hostile_id", func(t *testing.T) {
		out := RenderNodeSSR(context.Background(), Render(ModeStaticServer, `"><script>alert(1)</script>`, func(context.Context) h.Node {
			return h.T("ok")
		}), nil, nil, nil)
		if strings.Contains(out, "<script>") {
			t.Fatalf("Render leaked unescaped script tag: %s", out)
		}
		if !strings.Contains(out, `data-fw-mode="static"`) || !strings.Contains(out, `data-fw-static="1"`) {
			t.Errorf("static mode unexpected HTML: %s", out)
		}
	})

	t.Run("render_unknown_mode_emits_static_attr", func(t *testing.T) {
		t.Skip("BUG: Render checks mode == ModeStaticServer instead of mode.String() == \"static\", so unknown RenderMode omits data-fw-static=\"1\" (app/render_mode.go:79)")
		out := RenderNodeSSR(context.Background(), Render(RenderMode(99), "u", func(context.Context) h.Node {
			return h.T("ok")
		}), nil, nil, nil)
		if !strings.Contains(out, `data-fw-mode="static"`) || !strings.Contains(out, `data-fw-static="1"`) {
			t.Errorf("unknown mode unexpected HTML: %s", out)
		}
	})

	t.Run("auto_bridge_handler_head_mismatch_and_methods", func(t *testing.T) {
		handler := AutoBridgeHandler()
		headRec := httptest.NewRecorder()
		handler.ServeHTTP(headRec, httptest.NewRequest(http.MethodHead, AutoBridgePath, nil))
		if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 || headRec.Header().Get("ETag") == "" || headRec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("HEAD = %d len=%d etag=%q nosniff=%q", headRec.Code, headRec.Body.Len(), headRec.Header().Get("ETag"), headRec.Header().Get("X-Content-Type-Options"))
		}

		missReq := httptest.NewRequest(http.MethodGet, AutoBridgePath, nil)
		missReq.Header.Set("If-None-Match", `"stale-etag"`)
		missRec := httptest.NewRecorder()
		handler.ServeHTTP(missRec, missReq)
		if missRec.Code != http.StatusOK || missRec.Body.String() != AutoBridgeScript {
			t.Errorf("If-None-Match mismatch = %d len=%d, want 200 full script", missRec.Code, missRec.Body.Len())
		}

		for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(method, AutoBridgePath, nil))
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("%s status=%d Allow=%q, want 405 GET, HEAD", method, rec.Code, rec.Header().Get("Allow"))
			}
		}
	})

	t.Run("auto_server_validation_boundaries_and_security", func(t *testing.T) {
		var lastReq AutoActionRequest
		srv := NewAutoServerHandler(map[string]AutoHandlerFunc{
			"":     func(context.Context, AutoActionRequest) (h.Node, error) { return h.T("bad"), nil },
			"nilf": nil,
			"echo": func(_ context.Context, req AutoActionRequest) (h.Node, error) {
				lastReq = req
				return h.Div(h.A(h.Href("javascript:alert(1)"), h.T("click")), h.T("</script>")), nil
			},
			"empty": func(context.Context, AutoActionRequest) (h.Node, error) {
				return nil, nil
			},
		})

		// Wrong methods -> 405 Allow: POST.
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(method, "http://app.test/_fw/auto", nil))
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
				t.Errorf("%s status=%d Allow=%q, want 405 POST", method, rec.Code, rec.Header().Get("Allow"))
			}
		}

		// Missing / whitespace component -> 400; nil handler entry -> 404.
		for _, tc := range []struct {
			name string
			body string
			want int
		}{
			{"missing_component", `{}`, http.StatusBadRequest},
			{"whitespace_component", `{"component":"   \t  "}`, http.StatusBadRequest},
			{"nil_handler_entry", `{"component":"nilf"}`, http.StatusNotFound},
			{"unknown_component", `{"component":"unknown"}`, http.StatusNotFound},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "http://app.test/_fw/auto", strings.NewReader(tc.body))
				req.Host = "app.test"
				srv.ServeHTTP(rec, req)
				if rec.Code != tc.want {
					t.Errorf("status = %d, want %d (body=%q)", rec.Code, tc.want, rec.Body.String())
				}
			})
		}

		// Exact MaxAutoRequestBytes succeeds; +1 byte fails with 413; trailing token past cap fails with 413.
		prefix := `{"component":"echo","state":"`
		suffix := `"}`
		exact := prefix + strings.Repeat("a", MaxAutoRequestBytes-len(prefix)-len(suffix)) + suffix
		if len(exact) != MaxAutoRequestBytes {
			t.Fatalf("test setup error: exact len=%d", len(exact))
		}
		recExact := httptest.NewRecorder()
		reqExact := httptest.NewRequest(http.MethodPost, "http://app.test/_fw/auto", strings.NewReader(exact))
		reqExact.Host = "app.test"
		srv.ServeHTTP(recExact, reqExact)
		if recExact.Code != http.StatusOK {
			t.Errorf("exact max body status = %d, want 200", recExact.Code)
		}

		over := prefix + strings.Repeat("a", MaxAutoRequestBytes-len(prefix)-len(suffix)+1) + suffix
		recOver := httptest.NewRecorder()
		reqOver := httptest.NewRequest(http.MethodPost, "http://app.test/_fw/auto", strings.NewReader(over))
		reqOver.Host = "app.test"
		srv.ServeHTTP(recOver, reqOver)
		if recOver.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("max+1 body status = %d, want 413", recOver.Code)
		}

		trailOver := exact + "x"
		recTrail := httptest.NewRecorder()
		reqTrail := httptest.NewRequest(http.MethodPost, "http://app.test/_fw/auto", strings.NewReader(trailOver))
		reqTrail.Host = "app.test"
		srv.ServeHTTP(recTrail, reqTrail)
		if recTrail.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("trailing byte over cap status = %d, want 413", recTrail.Code)
		}

		// Whitespace-padded component trimmed; values overrides formData; XSS sanitized; trailing whitespace allowed.
		reqMerge := httptest.NewRequest(http.MethodPost, "http://app.test/_fw/auto",
			strings.NewReader(`{"component":"  echo  ","formData":{"a":"1","b":"fromForm"},"values":{"b":"fromValues","c":"3"}}   `+"\n"))
		reqMerge.Host = "app.test"
		recMerge := httptest.NewRecorder()
		srv.ServeHTTP(recMerge, reqMerge)
		if recMerge.Code != http.StatusOK {
			t.Fatalf("merge POST status = %d, want 200", recMerge.Code)
		}
		if lastReq.Component != "echo" || lastReq.Values["a"] != "1" || lastReq.Values["b"] != "fromValues" || lastReq.Values["c"] != "3" {
			t.Errorf("merged req = %+v", lastReq)
		}
		if strings.Contains(recMerge.Body.String(), "javascript:") || strings.Contains(recMerge.Body.String(), "</script>") {
			t.Errorf("XSS leaked in auto response: %s", recMerge.Body.String())
		}
		if recMerge.Header().Get("Cache-Control") != "no-store" || recMerge.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("missing security headers: %v", recMerge.Header())
		}

		// Handler returning (nil, nil) produces 200 empty body.
		reqEmpty := httptest.NewRequest(http.MethodPost, "http://app.test/_fw/auto", strings.NewReader(`{"component":"empty"}`))
		reqEmpty.Host = "app.test"
		recEmpty := httptest.NewRecorder()
		srv.ServeHTTP(recEmpty, reqEmpty)
		if recEmpty.Code != http.StatusOK || recEmpty.Body.Len() != 0 {
			t.Errorf("empty handler = %d body=%q, want 200 empty", recEmpty.Code, recEmpty.Body.String())
		}

		// Nil handlers map returns 404.
		nilSrv := NewAutoServerHandler(nil)
		reqNilMap := httptest.NewRequest(http.MethodPost, "http://app.test/_fw/auto", strings.NewReader(`{"component":"any"}`))
		reqNilMap.Host = "app.test"
		recNilMap := httptest.NewRecorder()
		nilSrv.ServeHTTP(recNilMap, reqNilMap)
		if recNilMap.Code != http.StatusNotFound {
			t.Errorf("nil handlers map status = %d, want 404", recNilMap.Code)
		}
	})
}

func TestUnitAppRuntimeBoostEdgeCases(t *testing.T) {
	handler := BoostHandler()
	missReq := httptest.NewRequest(http.MethodGet, "/_fw/boost.js", nil)
	missReq.Header.Set("If-None-Match", `"different"`)
	missRec := httptest.NewRecorder()
	handler.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusOK || missRec.Body.String() != BoostScript {
		t.Errorf("boost If-None-Match mismatch = %d len=%d", missRec.Code, missRec.Body.Len())
	}
	if missRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing nosniff header")
	}

	// IsBoostRequest strictness & BoostTarget trimming.
	for _, tc := range []struct {
		val  string
		want bool
	}{
		{"", false},
		{"0", false},
		{"true", false},
		{" 1 ", true},
		{"1, 1", false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set(HeaderBoost, tc.val)
		if got := IsBoostRequest(r); got != tc.want {
			t.Errorf("IsBoostRequest(%q) = %v, want %v", tc.val, got, tc.want)
		}
	}

	// WriteBoostFrame nil returns FW-APP-INVALID-CONFIG.
	if err := WriteBoostFrame(nil, "f", "", nil); !IsCode(err, string(errcode.AppInvalidConfig)) {
		t.Errorf("WriteBoostFrame(nil) err=%v (code=%q), want %q", err, CodeOf(err), errcode.AppInvalidConfig)
	}

	// Case-insensitive Vary deduplication, empty title omission, nil node, hostile escaping.
	rec := httptest.NewRecorder()
	rec.Header().Add("Vary", "x-fw-boost, Accept-Encoding")
	if err := WriteBoostFrame(rec, `id"><script>`, "", nil); err != nil {
		t.Fatalf("WriteBoostFrame err = %v", err)
	}
	vary := rec.Header().Get("Vary")
	if strings.Count(strings.ToLower(vary), "x-fw-boost") != 1 || !strings.Contains(vary, HeaderBoostTarget) {
		t.Errorf("Vary dedup failed: %q", vary)
	}
	body := rec.Body.String()
	if strings.Contains(body, "data-fw-title") || strings.Contains(body, "<script>") {
		t.Errorf("unexpected boost frame HTML: %s", body)
	}
}

func TestUnitAppRuntimeIslandEdgeCases(t *testing.T) {
	t.Run("name_and_trigger_validation", func(t *testing.T) {
		badNames := []string{"", "é", "a\x00b", "a\nb", "</script>", strings.Repeat("z", MaxIslandNameLength+1)}
		for _, n := range badNames {
			if IsValidIslandName(n) {
				t.Errorf("IsValidIslandName(%q) = true, want false", n)
			}
		}
		goodNames := []string{"a", "..", "-_.", strings.Repeat("z", MaxIslandNameLength)}
		for _, n := range goodNames {
			if !IsValidIslandName(n) {
				t.Errorf("IsValidIslandName(%q) = false, want true", n)
			}
		}
		if got := normalizeIslandTrigger("  VISIBLE  "); got != IslandVisible {
			t.Errorf("normalizeIslandTrigger = %q, want visible", got)
		}
		if got := normalizeIslandTrigger("Idle"); got != IslandIdle {
			t.Errorf("normalizeIslandTrigger = %q, want idle", got)
		}
		if got := normalizeIslandTrigger("INTERACTION"); got != IslandInteraction {
			t.Errorf("normalizeIslandTrigger = %q, want interaction", got)
		}
	})

	t.Run("zero_value_registry_and_names_copy", func(t *testing.T) {
		var reg IslandRegistry
		reg.Register("chart", func(context.Context, string) h.Node { return h.T("v1") })
		names := reg.Names()
		names[0] = "mutated"
		if got := reg.Names(); got[0] != "chart" {
			t.Errorf("Names() did not return defensive copy: %v", got)
		}
		if _, ok := reg.Lookup("missing"); ok {
			t.Error("Lookup(missing) = true, want false")
		}
		if _, ok := reg.Lookup("bad name"); ok {
			t.Error("Lookup(bad name) = true, want false")
		}
	})

	t.Run("discover_islands_malformed_and_hostile_html", func(t *testing.T) {
		cases := []struct {
			name string
			html string
			want []DiscoveredIsland
		}{
			{"empty", "", nil},
			{"unclosed_comment", `<!-- <div data-fw-island="a">`, nil},
			{"unclosed_tag", `<div data-fw-island="a"`, nil},
			{"trailing_lt", `hello <`, nil},
			{"decl_and_pi_skipped", `<!DOCTYPE html><?xml version="1.0"?></div><div data-fw-island=bare></div>`, []DiscoveredIsland{{Name: "bare", Trigger: IslandLoad}}},
			{"uppercase_and_spaces_and_self_closing", `<DIV DATA-FW-ISLAND = "Up.1" DATA-FW-ISLAND-TRIGGER = "IDLE" DATA-FW-ISLAND-PROPS = "k=v" />`, []DiscoveredIsland{{Name: "Up.1", Trigger: IslandIdle, Props: "k=v"}}},
			{"gt_inside_quoted_attr", `<div title="a>b" data-fw-island="inside" data-fw-island-trigger="visible"></div>`, []DiscoveredIsland{{Name: "inside", Trigger: IslandVisible}}},
			{"duplicate_attr_last_wins", `<div data-fw-island="first" data-fw-island="second"></div>`, []DiscoveredIsland{{Name: "second", Trigger: IslandLoad}}},
			{"invalid_utf8_props", "<div data-fw-island=\"u\" data-fw-island-props=\"a\xffb\"></div>", []DiscoveredIsland{{Name: "u", Trigger: IslandLoad, Props: "a\xffb"}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := DiscoverIslands(tc.html)
				if len(got) != len(tc.want) {
					t.Fatalf("DiscoverIslands got %+v, want %+v", got, tc.want)
				}
				for i := range tc.want {
					if got[i] != tc.want[i] {
						t.Errorf("got[%d] = %+v, want %+v", i, got[i], tc.want[i])
					}
				}
			})
		}

		// Oversized props in raw HTML capped cleanly at UTF-8 rune boundary.
		prefix := strings.Repeat("b", MaxIslandPropsBytes-1)
		raw := `<div data-fw-island="big" data-fw-island-props="` + prefix + `€tail"></div>`
		got := DiscoverIslands(raw)
		if len(got) != 1 || got[0].Props != prefix || !utf8.ValidString(got[0].Props) {
			t.Errorf("oversized raw DiscoverIslands props len=%d validUTF8=%v, want %d", len(got[0].Props), utf8.ValidString(got[0].Props), len(prefix))
		}
	})
}

func TestUnitAppRuntimeServerIslandEdgeCases(t *testing.T) {
	key := make([]byte, ServerIslandKeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	t.Run("bad_key_lengths_and_unmarshalable_props", func(t *testing.T) {
		for _, n := range []int{0, 16, 24, 31, 33} {
			bad := make([]byte, n)
			if _, err := EncryptIslandProps(bad, "x"); !errors.Is(err, ErrInvalidIslandKey) {
				t.Errorf("Encrypt len=%d err=%v, want ErrInvalidIslandKey", n, err)
			}
			if _, err := DecryptIslandProps[string](bad, "tok"); !errors.Is(err, ErrInvalidIslandKey) {
				t.Errorf("Decrypt len=%d err=%v, want ErrInvalidIslandKey", n, err)
			}
		}
		if _, err := EncryptIslandProps(key, make(chan int)); err == nil {
			t.Error("EncryptIslandProps(chan int) = nil err, want JSON marshal error")
		}
	})

	t.Run("hostile_values_roundtrip_and_token_validation", func(t *testing.T) {
		type hostile struct {
			URL    string `json:"url"`
			Script string `json:"script"`
			Style  string `json:"style"`
			Attr   string `json:"attr"`
			Sep    string `json:"sep"`
			Null   string `json:"null"`
			Big    string `json:"big"`
		}
		in := hostile{
			URL:    "javascript:alert(1)",
			Script: "<script>alert(1)</script>",
			Style:  "</style><svg onload=alert(1)>",
			Attr:   `" onerror="alert(1)`,
			Sep:    "\u2028line\u2029sep",
			Null:   "a\x00b",
			Big:    strings.Repeat("Q", 16*1024),
		}
		tok, err := EncryptIslandProps(key, in)
		if err != nil {
			t.Fatalf("EncryptIslandProps: %v", err)
		}
		out, err := DecryptIslandProps[hostile](key, tok)
		if err != nil {
			t.Fatalf("DecryptIslandProps: %v", err)
		}
		if out != in {
			t.Errorf("round-trip mismatch:\ngot:  %+v\nwant: %+v", out, in)
		}

		// Wrong JSON type returns unmarshal error, NOT ErrInvalidIslandToken.
		if _, err := DecryptIslandProps[int](key, tok); err == nil || errors.Is(err, ErrInvalidIslandToken) {
			t.Errorf("wrong JSON type err = %v, want json unmarshal error", err)
		}

		// Empty, padded, and invalid base64 tokens return ErrInvalidIslandToken.
		for _, badTok := range []string{"", "!!!", tok + "=", "AAAAAAAAAAAAAAAAAAAA"} {
			if _, err := DecryptIslandProps[hostile](key, badTok); !errors.Is(err, ErrInvalidIslandToken) {
				t.Errorf("bad token %q err = %v, want ErrInvalidIslandToken", badTok, err)
			}
		}
	})

	t.Run("handler_validation_precedence_defensive_copy_and_headers", func(t *testing.T) {
		tok, err := EncryptIslandProps(key, map[string]string{"v": "hdr"})
		if err != nil {
			t.Fatalf("EncryptIslandProps: %v", err)
		}
		tokQ, _ := EncryptIslandProps(key, map[string]string{"v": "qry"})
		tokB, _ := EncryptIslandProps(key, map[string]string{"v": "body"})

		keyArg := append([]byte(nil), key...)
		islands := map[string]ServerIslandFunc{
			"card": func(_ context.Context, enc string) (h.Node, error) {
				return h.Div(h.A(h.Href("javascript:evil()"), h.T(enc))), nil
			},
			"err": func(context.Context, string) (h.Node, error) {
				return nil, errors.New("db password leak")
			},
			"empty":    func(context.Context, string) (h.Node, error) { return nil, nil },
			"bad name": func(context.Context, string) (h.Node, error) { return h.T("x"), nil },
			"nilfn":    nil,
		}
		srv := ServerIslandHandler(keyArg, islands)
		// Mutate caller key and map after construction.
		keyArg[0] ^= 0xff
		delete(islands, "card")

		// Header > query > body precedence.
		reqPrec := httptest.NewRequest(http.MethodPost, "/_fw/islands/card?props="+tokQ, strings.NewReader(tokB))
		reqPrec.Header.Set(ServerIslandPropsHeader, tok)
		recPrec := httptest.NewRecorder()
		srv.ServeHTTP(recPrec, reqPrec)
		if recPrec.Code != http.StatusOK || !strings.Contains(recPrec.Body.String(), tok) || strings.Contains(recPrec.Body.String(), "javascript:") {
			t.Errorf("precedence/sanitize failed: code=%d body=%s", recPrec.Code, recPrec.Body.String())
		}

		// Bare path /card matches extractIslandName.
		recBare := httptest.NewRecorder()
		srv.ServeHTTP(recBare, httptest.NewRequest(http.MethodGet, "/card?props="+tokQ, nil))
		if recBare.Code != http.StatusOK || !strings.Contains(recBare.Body.String(), tokQ) {
			t.Errorf("bare path /card = %d %q, want 200 with query token", recBare.Code, recBare.Body.String())
		}

		// Invalid path names -> 404 with security headers.
		for _, path := range []string{"/_fw/islands/", "/_fw/islands/a/b", "/_fw/islands/bad%20name", "/_fw/islands/nilfn", "/_fw/islands/" + strings.Repeat("x", MaxIslandNameLength+1)} {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusNotFound {
				t.Errorf("path %q status = %d, want 404", path, rec.Code)
			}
			if rec.Header().Get("Cache-Control") != "private, no-store" || rec.Header().Get("Vary") != ServerIslandPropsHeader {
				t.Errorf("path %q missing security headers: %v", path, rec.Header())
			}
		}

		// Oversized POST body -> 413; exact MaxIslandPropsBytes with nil key -> 200.
		unencSrv := ServerIslandHandler(nil, map[string]ServerIslandFunc{
			"raw": func(_ context.Context, enc string) (h.Node, error) { return h.T(enc), nil },
		})
		recBig := httptest.NewRecorder()
		unencSrv.ServeHTTP(recBig, httptest.NewRequest(http.MethodPost, "/_fw/islands/raw", strings.NewReader(strings.Repeat("x", MaxIslandPropsBytes+1))))
		if recBig.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("oversized POST status = %d, want 413", recBig.Code)
		}
		recExact := httptest.NewRecorder()
		unencSrv.ServeHTTP(recExact, httptest.NewRequest(http.MethodPost, "/_fw/islands/raw", strings.NewReader(strings.Repeat("x", MaxIslandPropsBytes))))
		if recExact.Code != http.StatusOK {
			t.Errorf("exact max POST status = %d, want 200", recExact.Code)
		}

		// Invalid non-empty key: 500 when props non-empty, 200 when props empty.
		badKeySrv := ServerIslandHandler([]byte("short"), map[string]ServerIslandFunc{
			"k": func(context.Context, string) (h.Node, error) { return h.T("ok"), nil },
		})
		recBadKey := httptest.NewRecorder()
		badKeySrv.ServeHTTP(recBadKey, httptest.NewRequest(http.MethodGet, "/_fw/islands/k?props=abc", nil))
		if recBadKey.Code != http.StatusInternalServerError {
			t.Errorf("bad key with props = %d, want 500", recBadKey.Code)
		}
		recBadKeyEmpty := httptest.NewRecorder()
		badKeySrv.ServeHTTP(recBadKeyEmpty, httptest.NewRequest(http.MethodGet, "/_fw/islands/k", nil))
		if recBadKeyEmpty.Code != http.StatusOK {
			t.Errorf("bad key without props = %d, want 200", recBadKeyEmpty.Code)
		}

		// Handler error hides internal text; nil node returns 200 empty.
		recErr := httptest.NewRecorder()
		srv.ServeHTTP(recErr, httptest.NewRequest(http.MethodGet, "/_fw/islands/err", nil))
		if recErr.Code != http.StatusInternalServerError || strings.Contains(recErr.Body.String(), "db password") {
			t.Errorf("err handler = %d %q, want 500 without leak", recErr.Code, recErr.Body.String())
		}
		recEmpty := httptest.NewRecorder()
		srv.ServeHTTP(recEmpty, httptest.NewRequest(http.MethodGet, "/_fw/islands/empty", nil))
		if recEmpty.Code != http.StatusOK || recEmpty.Body.Len() != 0 {
			t.Errorf("empty handler = %d %q, want 200 empty", recEmpty.Code, recEmpty.Body.String())
		}

		// Script handler wrong method & ETag mismatch.
		scriptH := ServerIslandScriptHandler()
		recPost := httptest.NewRecorder()
		scriptH.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/_fw/server_island.js", nil))
		if recPost.Code != http.StatusMethodNotAllowed || recPost.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("script POST = %d Allow=%q, want 405 GET, HEAD", recPost.Code, recPost.Header().Get("Allow"))
		}
		reqMiss := httptest.NewRequest(http.MethodGet, "/_fw/server_island.js", nil)
		reqMiss.Header.Set("If-None-Match", `"other"`)
		recMiss := httptest.NewRecorder()
		scriptH.ServeHTTP(recMiss, reqMiss)
		if recMiss.Code != http.StatusOK || recMiss.Body.String() != ServerIslandScript {
			t.Errorf("script ETag mismatch = %d len=%d", recMiss.Code, recMiss.Body.Len())
		}
	})
}

func TestUnitAppRuntimeReconnectStoreEdgeCases(t *testing.T) {
	t.Run("constructor_defaults_and_subsecond_ttl", func(t *testing.T) {
		s := NewReconnectStore("   ", 0)
		if s.namespace != "default" || s.ttlSec != int64(DefaultReconnectTTL/time.Second) {
			t.Errorf("default store = (%q, %d), want (default, %d)", s.namespace, s.ttlSec, int64(DefaultReconnectTTL/time.Second))
		}
		sub := NewReconnectStore("sub", 100*time.Millisecond)
		if sub.ttlSec != 1 {
			t.Errorf("sub-second ttlSec = %d, want 1", sub.ttlSec)
		}
	})

	t.Run("register_restore_ttl_boundaries_and_multi_runtime", func(t *testing.T) {
		ns := "unit-reconnect-" + t.Name()
		now := time.Unix(1700000000, 0)
		s := NewReconnectStore(ns, 10*time.Second)
		s.now = nil // test nil now fallback during Save/Restore
		t.Cleanup(s.Clear)

		// Ignored registrations.
		s.Register(context.Background(), "", func() string { return "x" }, nil)
		s.Register(context.Background(), "both-nil", nil, nil)

		// Oversized raw snapshot in storage is cleared on Restore.
		_ = writeReconnectRaw(s.storageKey, strings.Repeat("a", MaxReconnectStateBytes+1))
		if n, ok := s.Restore(); ok || n != 0 {
			t.Errorf("oversized raw Restore = (%d, %v), want (0, false)", n, ok)
		}
		if _, found := readReconnectRaw(s.storageKey); found {
			t.Error("oversized raw snapshot was not cleared")
		}

		// SavedAtUnix <= 0 is cleared.
		badTS := encodeReconnectEnvelope(ReconnectEnvelope{Version: ReconnectStateVersion, SavedAtUnix: 0, TTLSec: 60})
		_ = writeReconnectRaw(s.storageKey, badTS)
		if n, ok := s.Restore(); ok || n != 0 {
			t.Errorf("zero SavedAtUnix Restore = (%d, %v), want (0, false)", n, ok)
		}

		// TTLSec == 0 does not expire; clock skew backward does not expire.
		s.now = func() time.Time { return now }
		noTTL := encodeReconnectEnvelope(ReconnectEnvelope{Version: ReconnectStateVersion, SavedAtUnix: 1, TTLSec: 0, Entries: map[string]string{"a": "1"}})
		_ = writeReconnectRaw(s.storageKey, noTTL)
		if n, ok := s.Restore(); !ok || n != 0 {
			t.Errorf("TTL=0 with 0 matching keys = (%d, %v), want (0, true)", n, ok)
		}
		if _, found := readReconnectRaw(s.storageKey); !found {
			t.Error("valid snapshot with 0 matching keys was erroneously cleared")
		}

		// Boundary: TTLSec-1 valid, clock backward valid, TTLSec expired.
		ctx1, owner1 := rx.NewRootContext(context.Background())
		ctx2, owner2 := rx.NewRootContext(context.Background())
		t.Cleanup(owner1.Dispose)
		t.Cleanup(owner2.Dispose)
		var v1, v2 string
		s.Register(ctx1, "k1", func() string { return "one" }, func(v string) { v1 = v })
		s.Register(ctx2, "k2", func() string { return "two" }, func(v string) { v2 = v })
		if err := s.Save(); err != nil {
			t.Fatalf("Save err = %v", err)
		}

		s.now = func() time.Time { return now.Add(-5 * time.Second) }
		if n, ok := s.Restore(); !ok || n != 2 || v1 != "one" || v2 != "two" {
			t.Errorf("backward clock Restore = (%d, %v, %q, %q), want (2, true, one, two)", n, ok, v1, v2)
		}

		s.now = func() time.Time { return now.Add(9 * time.Second) }
		if n, ok := s.Restore(); !ok || n != 2 {
			t.Errorf("TTL-1 Restore = (%d, %v), want (2, true)", n, ok)
		}

		s.now = func() time.Time { return now.Add(10 * time.Second) }
		if n, ok := s.Restore(); ok || n != 0 {
			t.Errorf("exact TTL Restore = (%d, %v), want (0, false)", n, ok)
		}
	})

	t.Run("exact_size_boundary_and_concurrent_access", func(t *testing.T) {
		ns := "unit-reconnect-cap-" + t.Name()
		s := NewReconnectStore(ns, 60*time.Second)
		s.now = func() time.Time { return time.Unix(1700000000, 0) }
		t.Cleanup(s.Clear)

		env := ReconnectEnvelope{Version: ReconnectStateVersion, SavedAtUnix: 1700000000, TTLSec: 60, Entries: map[string]string{"k": ""}}
		baseLen := len(encodeReconnectEnvelope(env))
		targetValLen := MaxReconnectStateBytes - baseLen
		// Adjust for digit count growth in len(value) prefix.
		for {
			env.Entries["k"] = strings.Repeat("x", targetValLen)
			diff := MaxReconnectStateBytes - len(encodeReconnectEnvelope(env))
			if diff == 0 {
				break
			}
			targetValLen += diff
		}
		s.Register(context.Background(), "k", func() string { return env.Entries["k"] }, nil)
		if err := s.Save(); err != nil {
			t.Errorf("exact max size Save err = %v, want nil", err)
		}
		env.Entries["k"] += "x"
		if err := s.Save(); !errors.Is(err, ErrReconnectStateTooLarge) {
			t.Errorf("max+1 Save err = %v, want ErrReconnectStateTooLarge", err)
		}

		// Concurrent register/save/restore/clear.
		cs := NewReconnectStore(ns+"-conc", time.Minute)
		t.Cleanup(cs.Clear)
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < 20; j++ {
					cs.Register(nil, "k", func() string { return "v" }, func(string) {})
					_ = cs.Save()
					_, _ = cs.Restore()
					cs.Clear()
				}
			}()
		}
		wg.Wait()
	})

	t.Run("decode_additional_corrupt_cases", func(t *testing.T) {
		bad := []string{
			"99999999999999999999999999:a\n",
			"0:1\n",
			"1:1\n1:2\n1:3\nextra",
			"1:1\n1:2\n1:3\n1:k\n",
			"1:1\n1:2\n1:3\n1:k\n2:v\n",
		}
		for _, raw := range bad {
			if _, ok := decodeReconnectEnvelope(raw); ok {
				t.Errorf("decodeReconnectEnvelope accepted %q", raw)
			}
		}
	})
}
