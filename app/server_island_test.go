//go:build !js || !wasm

package app

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func testIslandKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, ServerIslandKeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	return key
}

func TestEncryptDecryptIslandPropsRoundTrip(t *testing.T) {
	type payload struct {
		UserID string   `json:"user_id"`
		Role   string   `json:"role"`
		Scopes []string `json:"scopes"`
	}

	key := testIslandKey(t)
	want := payload{
		UserID: "usr_42",
		Role:   "admin",
		Scopes: []string{"read", "write"},
	}

	tok1, err := EncryptIslandProps(key, want)
	if err != nil {
		t.Fatalf("EncryptIslandProps #1: %v", err)
	}
	tok2, err := EncryptIslandProps(key, want)
	if err != nil {
		t.Fatalf("EncryptIslandProps #2: %v", err)
	}
	if tok1 == tok2 {
		t.Fatalf("expected random nonce to produce distinct tokens, both = %q", tok1)
	}
	if strings.ContainsAny(tok1, "+/=") {
		t.Fatalf("expected unpadded base64url token, got %q", tok1)
	}

	got, err := DecryptIslandProps[payload](key, tok1)
	if err != nil {
		t.Fatalf("DecryptIslandProps: %v", err)
	}
	if got.UserID != want.UserID || got.Role != want.Role || len(got.Scopes) != len(want.Scopes) {
		t.Fatalf("decrypted payload = %+v, want %+v", got, want)
	}
}

func TestEncryptDecryptIslandPropsRejectsBadKeyAndTampering(t *testing.T) {
	shortKey := []byte("too-short")
	if _, err := EncryptIslandProps(shortKey, map[string]string{"a": "b"}); !errors.Is(err, ErrInvalidIslandKey) {
		t.Fatalf("EncryptIslandProps short key err = %v, want ErrInvalidIslandKey", err)
	}
	if _, err := DecryptIslandProps[map[string]string](shortKey, "abc"); !errors.Is(err, ErrInvalidIslandKey) {
		t.Fatalf("DecryptIslandProps short key err = %v, want ErrInvalidIslandKey", err)
	}

	key := testIslandKey(t)
	otherKey := testIslandKey(t)
	tok, err := EncryptIslandProps(key, map[string]string{"secret": "42"})
	if err != nil {
		t.Fatalf("EncryptIslandProps: %v", err)
	}

	// Wrong key fails authentication.
	if _, err := DecryptIslandProps[map[string]string](otherKey, tok); !errors.Is(err, ErrInvalidIslandToken) {
		t.Fatalf("DecryptIslandProps wrong key err = %v, want ErrInvalidIslandToken", err)
	}

	// Mutated token fails authentication (flip a middle character so it always
	// changes decoded ciphertext/tag bits rather than trailing base64 padding bits).
	mid := len(tok) / 2
	replacement := byte('A')
	if tok[mid] == 'A' {
		replacement = 'B'
	}
	flipped := tok[:mid] + string(replacement) + tok[mid+1:]
	if _, err := DecryptIslandProps[map[string]string](key, flipped); !errors.Is(err, ErrInvalidIslandToken) {
		t.Fatalf("DecryptIslandProps tampered token err = %v, want ErrInvalidIslandToken", err)
	}

	// Short/garbage token fails cleanly.
	if _, err := DecryptIslandProps[map[string]string](key, "not-valid"); !errors.Is(err, ErrInvalidIslandToken) {
		t.Fatalf("DecryptIslandProps truncated token err = %v, want ErrInvalidIslandToken", err)
	}
}

func TestServerIslandSSRAndHandler(t *testing.T) {
	type greetingProps struct {
		Name string `json:"name"`
	}

	key := testIslandKey(t)
	tok, err := EncryptIslandProps(key, greetingProps{Name: "Ada"})
	if err != nil {
		t.Fatalf("EncryptIslandProps: %v", err)
	}

	placeholder := h.ServerIsland(
		"/_fw/islands/greeting",
		h.Span(h.T("Loading...")),
		h.ServerIslandProps(tok),
		h.ServerIslandID("greet-box"),
	)
	placeholderHTML := RenderNodeSSR(context.Background(), placeholder, nil, nil, nil)
	wantPlaceholder := `<div data-fw-server-island="/_fw/islands/greeting" data-fw-props="` + tok + `" id="greet-box"><span>Loading...</span></div>`
	if placeholderHTML != wantPlaceholder {
		t.Fatalf("placeholder HTML:\ngot:  %s\nwant: %s", placeholderHTML, wantPlaceholder)
	}

	handler := ServerIslandHandler(key, map[string]ServerIslandFunc{
		"greeting": func(_ context.Context, enc string) (h.Node, error) {
			p, err := DecryptIslandProps[greetingProps](key, enc)
			if err != nil {
				return nil, err
			}
			return h.P(h.T("Hello, " + p.Name)), nil
		},
	})

	// GET with X-FW-Island-Props header.
	req := httptest.NewRequest(http.MethodGet, "/_fw/islands/greeting", nil)
	req.Header.Set(ServerIslandPropsHeader, tok)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET header status = %d, want 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("Cache-Control = %q, want %q", cc, "private, no-store")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/html; charset=utf-8")
	}
	if body := rec.Body.String(); body != `<p>Hello, Ada</p>` {
		t.Fatalf("GET header body = %q, want %q", body, `<p>Hello, Ada</p>`)
	}

	// GET with ?props= query parameter.
	reqQ := httptest.NewRequest(http.MethodGet, "/_fw/islands/greeting?props="+tok, nil)
	recQ := httptest.NewRecorder()
	handler.ServeHTTP(recQ, reqQ)
	if recQ.Code != http.StatusOK || recQ.Body.String() != `<p>Hello, Ada</p>` {
		t.Fatalf("GET query = %d %q, want 200 <p>Hello, Ada</p>", recQ.Code, recQ.Body.String())
	}

	// POST with encrypted token body.
	reqP := httptest.NewRequest(http.MethodPost, "/_fw/islands/greeting", strings.NewReader(tok))
	recP := httptest.NewRecorder()
	handler.ServeHTTP(recP, reqP)
	if recP.Code != http.StatusOK || recP.Body.String() != `<p>Hello, Ada</p>` {
		t.Fatalf("POST body = %d %q, want 200 <p>Hello, Ada</p>", recP.Code, recP.Body.String())
	}

	// Tampered token rejected with 400.
	reqBad := httptest.NewRequest(http.MethodGet, "/_fw/islands/greeting", nil)
	reqBad.Header.Set(ServerIslandPropsHeader, "tampered-token")
	recBad := httptest.NewRecorder()
	handler.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("tampered status = %d, want 400", recBad.Code)
	}

	// Unknown island returns 404.
	req404 := httptest.NewRequest(http.MethodGet, "/_fw/islands/missing", nil)
	rec404 := httptest.NewRecorder()
	handler.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", rec404.Code)
	}

	// Disallowed method returns 405.
	req405 := httptest.NewRequest(http.MethodDelete, "/_fw/islands/greeting", nil)
	rec405 := httptest.NewRecorder()
	handler.ServeHTTP(rec405, req405)
	if rec405.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE status = %d, want 405", rec405.Code)
	}
}

func TestServerIslandScriptAndHandler(t *testing.T) {
	if len(ServerIslandScript) >= 1536 {
		t.Fatalf("ServerIslandScript size = %d bytes, want < 1536", len(ServerIslandScript))
	}
	if strings.Contains(ServerIslandScript, "eval(") || strings.Contains(ServerIslandScript, "new Function") {
		t.Fatalf("ServerIslandScript must not contain eval or new Function")
	}
	for _, want := range []string{
		"data-fw-server-island",
		"data-fw-props",
		"X-FW-Island-Props",
		"DOMContentLoaded",
		"trustedTypes",
		`"fw"`,
	} {
		if !strings.Contains(ServerIslandScript, want) {
			t.Errorf("ServerIslandScript missing %q", want)
		}
	}

	h := ServerIslandScriptHandler()

	// GET returns script with quoted ETag.
	req := httptest.NewRequest(http.MethodGet, "/_fw/server_island.js", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET script status = %d, want 200", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag = %q, want quoted ETag", etag)
	}
	if rec.Body.String() != ServerIslandScript {
		t.Fatalf("script body mismatch")
	}

	// Conditional GET returns 304.
	req304 := httptest.NewRequest(http.MethodGet, "/_fw/server_island.js", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	h.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match status = %d, want 304", rec304.Code)
	}
	if rec304.Body.Len() != 0 {
		t.Fatalf("304 body length = %d, want 0", rec304.Body.Len())
	}

	// HEAD returns 200 with empty body.
	reqHead := httptest.NewRequest(http.MethodHead, "/_fw/server_island.js", nil)
	recHead := httptest.NewRecorder()
	h.ServeHTTP(recHead, reqHead)
	if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 {
		t.Fatalf("HEAD = %d len=%d, want 200 len=0", recHead.Code, recHead.Body.Len())
	}
}

func TestServerIslandHandlerShipsCSSChunk(t *testing.T) {
	handler := ServerIslandHandler(nil, map[string]ServerIslandFunc{
		"badge": func(_ context.Context, _ string) (h.Node, error) {
			return h.Div(css.Style(css.Padding("4px")), h.T("ok")), nil
		},
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_fw/islands/badge", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(body, `data-fw-css-chunk="partial"`) || !strings.Contains(body, "padding:4px") {
		t.Fatalf("island response omitted its CSS chunk: %s", body)
	}
	if strings.Contains(body, "<style") {
		t.Fatalf("island response must not emit a bare <style> without a nonce: %s", body)
	}
}
