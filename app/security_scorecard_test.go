//go:build !js || !wasm

package app_test

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/auth"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

type scorecardUser struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

func extractCSPNonce(csp, directive string) string {
	for _, part := range strings.Split(csp, ";") {
		part = strings.TrimSpace(part)
		if !strings.HasPrefix(part, directive+" ") {
			continue
		}
		for _, tok := range strings.Fields(part) {
			if strings.HasPrefix(tok, "'nonce-") && strings.HasSuffix(tok, "'") {
				return strings.TrimSuffix(strings.TrimPrefix(tok, "'nonce-"), "'")
			}
		}
	}
	return ""
}

func scorecardCompressGzip(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(data); err != nil {
		t.Fatalf("gzip write failed: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close failed: %v", err)
	}
	return buf.Bytes()
}

func scorecardCompressFlate(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		t.Fatalf("flate.NewWriter failed: %v", err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatalf("flate write failed: %v", err)
	}
	if err := fw.Close(); err != nil {
		t.Fatalf("flate close failed: %v", err)
	}
	return buf.Bytes()
}

// TestDefaultSecurityScorecard boots a default GoWebFrameWerks application
// (app.New + a.Handler + app.NewServer + rpc.Registry + auth + sanitize + css/tw)
// and live-verifies all 10 default security controls documented in
// docs/SECURITY_SCORECARD.md.
func TestDefaultSecurityScorecard(t *testing.T) {
	// Shared hostile inputs used across SSR and sanitization checks.
	const (
		hostileImg    = `<img src=x onerror=alert(1)>`
		hostileScript = `<script>alert('xss')</script>`
		hostileSVG    = `<svg onload=alert(1)>`
	)

	// Boot a default GoWebFrameWerks app with router + RPC registry.
	reg := rpc.NewRegistry()
	echoAct := rpc.Action[string, string](reg, "scorecard.echo")
	boomErrAct := rpc.Action[string, string](reg, "scorecard.boomErr")
	boomPanicAct := rpc.Action[string, string](reg, "scorecard.boomPanic")

	var echoHits atomic.Int64
	rpc.Handle(reg, echoAct, func(_ context.Context, in string) (string, error) {
		echoHits.Add(1)
		return "echo:" + in, nil
	})
	rpc.Handle(reg, boomErrAct, func(_ context.Context, _ string) (string, error) {
		return "", errors.New("postgres://admin:super-secret-db-password@db.internal:5432/prod refused")
	})
	rpc.Handle(reg, boomPanicAct, func(_ context.Context, _ string) (string, error) {
		panic("secret-api-key-99999 leaked in internal/secrets.go:42")
	})

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Main(
			tw.Class("p-4 text-slate-900"),
			h.H1(h.T("Default Security Scorecard")),
		)
	})
	mux.Handle("/xss", func(_ context.Context, _ *router.Context) h.Node {
		sig := rx.New(hostileSVG)
		return h.Div(
			h.P(h.T(hostileImg)),
			h.P(h.T(hostileScript)),
			h.P(h.BindText(sig.Get)),
			h.Div(h.RawHTML(sanitize.HTML(
				`<p>ok</p>`+hostileImg+hostileScript+hostileSVG,
				sanitize.DefaultPolicy(),
			))),
		)
	})
	mux.Handle("/urls", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(
			h.A(h.Href("javascript:alert(1)"), h.T("js-link")),
			h.A(h.Href("java\tscript:alert(1)"), h.T("tab-js-link")),
			h.Img(h.Src("data:text/html,<script>alert(1)</script>")),
			h.A(h.Href("vbscript:msgbox(1)"), h.T("vbs-link")),
			h.Img(h.Srcset(
				"javascript:alert(1) 1x, https://cdn.example/safe.png 2x, data:text/html,<svg/onload=alert(1)> 3x, vbscript:msgbox(1) 4x",
			)),
		)
	})

	a := app.New(mux, app.WithRPC(reg))
	// Zero-option default handler: no custom CSP, no custom security middleware.
	defaultHandler := a.Handler()

	// Verify app.NewServer ships Slowloris-safe defaults on top of defaultHandler.
	defaultSrv := app.NewServer("127.0.0.1:0", defaultHandler)
	if defaultSrv.ReadHeaderTimeout <= 0 || defaultSrv.ReadTimeout <= 0 || defaultSrv.IdleTimeout <= 0 || defaultSrv.MaxHeaderBytes <= 0 {
		t.Fatalf("app.NewServer missing Slowloris-safe timeouts/limits: %+v", defaultSrv)
	}

	// Boot a live HTTP test server backed by the default handler.
	ts := httptest.NewServer(defaultHandler)
	defer ts.Close()

	// 1. Strict CSP header by default
	t.Run("01_StrictCSPByDefault", func(t *testing.T) {
		getPage := func() (string, string) {
			resp, err := ts.Client().Get(ts.URL + "/")
			if err != nil {
				t.Fatalf("GET /: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			return resp.Header.Get("Content-Security-Policy"), string(body)
		}

		csp1, html1 := getPage()
		csp2, _ := getPage()

		for _, directive := range []string{
			"default-src 'self'",
			"script-src 'self'",
			"style-src 'self'",
			"worker-src 'self'",
			"object-src 'none'",
			"base-uri 'none'",
			"frame-ancestors 'none'",
		} {
			if !strings.Contains(csp1, directive) {
				t.Errorf("default CSP missing %q: %s", directive, csp1)
			}
		}

		// Must contain zero 'unsafe-inline' and zero 'unsafe-eval'
		// (note: 'wasm-unsafe-eval' is intentionally distinct from 'unsafe-eval').
		if strings.Contains(csp1, "'unsafe-inline'") {
			t.Errorf("default CSP must not allow 'unsafe-inline': %s", csp1)
		}
		if strings.Contains(csp1, "'unsafe-eval'") {
			t.Errorf("default CSP must not allow 'unsafe-eval': %s", csp1)
		}

		nonce1 := extractCSPNonce(csp1, "script-src")
		nonce2 := extractCSPNonce(csp2, "script-src")
		styleNonce1 := extractCSPNonce(csp1, "style-src")
		if nonce1 == "" || nonce2 == "" {
			t.Fatalf("expected non-empty per-request CSP nonces, got %q and %q", nonce1, nonce2)
		}
		if nonce1 != styleNonce1 {
			t.Errorf("script-src nonce %q != style-src nonce %q", nonce1, styleNonce1)
		}
		if nonce1 == nonce2 {
			t.Errorf("expected unique per-request CSP nonces, got identical %q", nonce1)
		}

		rawNonce, err := base64.RawStdEncoding.DecodeString(nonce1)
		if err != nil {
			t.Fatalf("CSP nonce %q is not valid raw-base64: %v", nonce1, err)
		}
		if len(rawNonce) != 16 {
			t.Errorf("CSP nonce entropy = %d bytes (%d bits), want 16 bytes (128 bits)", len(rawNonce), len(rawNonce)*8)
		}
		if !strings.Contains(html1, `nonce="`+nonce1+`"`) {
			t.Errorf("expected SSR HTML to embed matching CSP nonce %q", nonce1)
		}
	})

	// 2. Security response headers by default
	t.Run("02_SecurityResponseHeadersByDefault", func(t *testing.T) {
		resp, err := ts.Client().Get(ts.URL + "/")
		if err != nil {
			t.Fatalf("GET /: %v", err)
		}
		resp.Body.Close()

		if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
		}
		if got := resp.Header.Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
			t.Errorf("Referrer-Policy = %q, want strict-origin-when-cross-origin", got)
		}
		csp := resp.Header.Get("Content-Security-Policy")
		xfo := resp.Header.Get("X-Frame-Options")
		if !strings.Contains(csp, "frame-ancestors 'none'") && xfo != "DENY" && xfo != "SAMEORIGIN" {
			t.Errorf("missing clickjacking header: CSP=%q X-Frame-Options=%q", csp, xfo)
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
			t.Errorf("HTML Cache-Control = %q, want no-cache", got)
		}

		// RPC responses also ship CORP + nosniff + no-store by default.
		rpcReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/_fw/rpc/scorecard.echo", strings.NewReader(`"ping"`))
		rpcReq.Header.Set("Content-Type", "application/json")
		rpcResp, err := ts.Client().Do(rpcReq)
		if err != nil {
			t.Fatalf("POST RPC: %v", err)
		}
		rpcResp.Body.Close()
		if rpcResp.StatusCode != http.StatusOK {
			t.Fatalf("RPC status = %d, want 200", rpcResp.StatusCode)
		}
		if got := rpcResp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("RPC X-Content-Type-Options = %q, want nosniff", got)
		}
		if got := rpcResp.Header.Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
			t.Errorf("RPC Cross-Origin-Resource-Policy = %q, want same-origin", got)
		}
		if got := rpcResp.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("RPC Cache-Control = %q, want no-store", got)
		}
	})

	// 3. HTML/DOM XSS safety by default
	t.Run("03_HTMLDOMXSSSafetyByDefault", func(t *testing.T) {
		resp, err := ts.Client().Get(ts.URL + "/xss")
		if err != nil {
			t.Fatalf("GET /xss: %v", err)
		}
		defer resp.Body.Close()
		bodyBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read /xss body: %v", err)
		}
		body := string(bodyBytes)

		for _, hostile := range []string{hostileImg, hostileScript, hostileSVG} {
			if strings.Contains(body, hostile) {
				t.Errorf("SSR HTML contained unescaped hostile payload %q", hostile)
			}
		}
		for _, wantEscaped := range []string{
			`&lt;img src=x onerror=alert(1)&gt;`,
			`&lt;script&gt;alert(&#39;xss&#39;)&lt;/script&gt;`,
			`&lt;svg onload=alert(1)&gt;`,
		} {
			if !strings.Contains(body, wantEscaped) {
				t.Errorf("SSR HTML missing expected escaped literal text %q", wantEscaped)
			}
		}
		if strings.Contains(body, "onerror=") && !strings.Contains(body, "&lt;img src=x onerror=") {
			t.Errorf("unexpected raw onerror attribute in SSR HTML")
		}
		if strings.Contains(body, "<svg") {
			t.Errorf("raw <svg> tag leaked into SSR HTML")
		}
	})

	// 4. URL & srcset scheme sanitization by default
	t.Run("04_URLAndSrcsetSanitizationByDefault", func(t *testing.T) {
		resp, err := ts.Client().Get(ts.URL + "/urls")
		if err != nil {
			t.Fatalf("GET /urls: %v", err)
		}
		defer resp.Body.Close()
		bodyBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read /urls body: %v", err)
		}
		body := string(bodyBytes)
		lower := strings.ToLower(body)

		for _, forbidden := range []string{"javascript:", "data:text/html", "vbscript:"} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("SSR HTML leaked disallowed URL scheme %q in %s", forbidden, body)
			}
		}
		if !strings.Contains(body, `href="about:blank"`) {
			t.Errorf("expected unsafe href to sanitize to about:blank, got %s", body)
		}
		if !strings.Contains(body, `src="about:blank"`) {
			t.Errorf("expected unsafe src to sanitize to about:blank, got %s", body)
		}
		if !strings.Contains(body, `srcset="https://cdn.example/safe.png 2x"`) {
			t.Errorf("expected srcset to retain only safe candidate, got %s", body)
		}

		// Direct sanitize.URL / sanitize.Srcset primitive checks.
		for _, bad := range []string{
			"javascript:alert(1)",
			"java\tscript:alert(1)",
			"data:text/html,<script>alert(1)</script>",
			"vbscript:msgbox(1)",
		} {
			if safe, ok := sanitize.URL(bad); ok || safe != "about:blank" {
				t.Errorf("sanitize.URL(%q) = (%q, %v), want (about:blank, false)", bad, safe, ok)
			}
		}
		gotSrcset := sanitize.Srcset("javascript:alert(1) 1x, https://cdn.example/ok.png 2x, data:text/html,x 3x")
		if gotSrcset != "https://cdn.example/ok.png 2x" {
			t.Errorf("sanitize.Srcset = %q, want %q", gotSrcset, "https://cdn.example/ok.png 2x")
		}
	})

	// 5. CSS value injection rejection by default
	t.Run("05_CSSValueInjectionRejectionByDefault", func(t *testing.T) {
		badValues := []string{
			"red;background:blue",
			"red{color:blue",
			"red}body{color:blue",
			"red/*comment*/",
			"url(https://evil.example/leak.png)",
			"expression(alert(1))",
			"</style><script>alert(1)</script>",
		}
		for _, v := range badValues {
			if err := css.ValidateCSSValue(v); err == nil {
				t.Errorf("css.ValidateCSSValue(%q) = nil, want injection error", v)
			}
		}
		for _, safe := range []string{"#2563eb", "1rem 1.5rem", "rgb(37 99 235 / 80%)"} {
			if err := css.ValidateCSSValue(safe); err != nil {
				t.Errorf("css.ValidateCSSValue(%q) unexpected error: %v", safe, err)
			}
		}

		badTWClasses := []string{
			"bg-[red;color:blue]",
			"bg-[red{color:blue]",
			"bg-[red}body{color:blue]",
			"bg-[red/*comment*/]",
			"bg-[url(https://evil.example/a.png)]",
			"bg-[expression(alert(1))]",
			"bg-[</style><script>alert(1)</script>]",
		}
		for _, cls := range badTWClasses {
			if _, err := tw.Parse(cls); err == nil {
				t.Errorf("tw.Parse(%q) = nil, want injection error", cls)
			}
			if bad := tw.ValidateClassList(cls); len(bad) == 0 {
				t.Errorf("tw.ValidateClassList(%q) returned no bad tokens", cls)
			}
		}
		if _, err := tw.Parse("flex items-center bg-blue-600 text-white p-4"); err != nil {
			t.Errorf("tw.Parse valid utilities failed: %v", err)
		}
	})

	// 6. CSRF Cross-Origin Protection by default
	t.Run("06_CSRFCrossOriginProtectionByDefault", func(t *testing.T) {
		// 6a. Cross-site POST via Sec-Fetch-Site: cross-site -> 403 FW-RPC-CSRF.
		reqCrossSite := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/rpc/scorecard.echo", strings.NewReader(`"csrf"`))
		reqCrossSite.Host = "app.example"
		reqCrossSite.Header.Set("Content-Type", "application/json")
		reqCrossSite.Header.Set("Sec-Fetch-Site", "cross-site")
		recCrossSite := httptest.NewRecorder()
		defaultHandler.ServeHTTP(recCrossSite, reqCrossSite)
		if recCrossSite.Code != http.StatusForbidden {
			t.Fatalf("cross-site POST status = %d, want 403 (body=%s)", recCrossSite.Code, recCrossSite.Body.String())
		}
		if !strings.Contains(recCrossSite.Body.String(), string(errcode.RPCCSRF)) {
			t.Errorf("cross-site POST body missing %s: %s", errcode.RPCCSRF, recCrossSite.Body.String())
		}

		// 6b. Mismatched Origin POST without Sec-Fetch-Site -> 403 FW-RPC-CSRF.
		reqBadOrigin := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/rpc/scorecard.echo", strings.NewReader(`"csrf"`))
		reqBadOrigin.Host = "app.example"
		reqBadOrigin.Header.Set("Content-Type", "application/json")
		reqBadOrigin.Header.Set("Origin", "https://evil.example")
		recBadOrigin := httptest.NewRecorder()
		defaultHandler.ServeHTTP(recBadOrigin, reqBadOrigin)
		if recBadOrigin.Code != http.StatusForbidden {
			t.Fatalf("mismatched Origin POST status = %d, want 403 (body=%s)", recBadOrigin.Code, recBadOrigin.Body.String())
		}
		if !strings.Contains(recBadOrigin.Body.String(), string(errcode.RPCCSRF)) {
			t.Errorf("mismatched Origin POST body missing %s: %s", errcode.RPCCSRF, recBadOrigin.Body.String())
		}

		// 6c. Same-origin POST succeeds.
		reqSameOrigin := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/rpc/scorecard.echo", strings.NewReader(`"ok"`))
		reqSameOrigin.Host = "app.example"
		reqSameOrigin.Header.Set("Content-Type", "application/json")
		reqSameOrigin.Header.Set("Origin", "http://app.example")
		reqSameOrigin.Header.Set("Sec-Fetch-Site", "same-origin")
		recSameOrigin := httptest.NewRecorder()
		defaultHandler.ServeHTTP(recSameOrigin, reqSameOrigin)
		if recSameOrigin.Code != http.StatusOK {
			t.Fatalf("same-origin POST status = %d, want 200 (body=%s)", recSameOrigin.Code, recSameOrigin.Body.String())
		}
	})

	// 7. Compressed body zip-bomb limit by default
	t.Run("07_CompressedBodyZipBombLimitByDefault", func(t *testing.T) {
		// 7a. Default RPC handler caps uncompressed bodies at 1 MiB (http.MaxBytesReader).
		oversizedPlain := `"` + strings.Repeat("a", (1<<20)+1024) + `"`
		reqPlain := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/rpc/scorecard.echo", strings.NewReader(oversizedPlain))
		reqPlain.Header.Set("Content-Type", "application/json")
		recPlain := httptest.NewRecorder()
		defaultHandler.ServeHTTP(recPlain, reqPlain)
		if recPlain.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversized uncompressed RPC status = %d, want 413", recPlain.Code)
		}
		if !strings.Contains(recPlain.Body.String(), string(errcode.RPCTooLarge)) {
			t.Errorf("oversized uncompressed RPC missing %s: %s", errcode.RPCTooLarge, recPlain.Body.String())
		}

		// 7b. Default zero-arg app.WithPayloadHandling() bounds both gzip and deflate
		// streams (2 MiB compressed, 4 MiB decompressed) and aborts zip bombs before
		// full decompression without invoking the RPC handler.
		payloadHandler := a.Handler(app.WithPayloadHandling())
		beforeHits := echoHits.Load()

		// 8 MiB of zeros compresses to ~8 KiB (well under 2 MiB wire cap) and
		// exceeds the default 4 MiB decompressed cap.
		rawBomb := make([]byte, 8<<20)
		for _, tc := range []struct {
			encoding string
			body     []byte
		}{
			{"gzip", scorecardCompressGzip(t, rawBomb)},
			{"deflate", scorecardCompressFlate(t, rawBomb)},
		} {
			req := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/rpc/scorecard.echo", bytes.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Content-Encoding", tc.encoding)
			rec := httptest.NewRecorder()
			payloadHandler.ServeHTTP(rec, req)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("%s zip bomb status = %d, want 413 (body=%s)", tc.encoding, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), string(errcode.RPCTooLarge)) {
				t.Errorf("%s zip bomb missing %s: %s", tc.encoding, errcode.RPCTooLarge, rec.Body.String())
			}
		}
		if echoHits.Load() != beforeHits {
			t.Errorf("RPC handler was invoked on rejected zip-bomb requests")
		}

		// Legitimate compressed JSON payload round-trips cleanly.
		validGzip := scorecardCompressGzip(t, []byte(`"compressed-ok"`))
		reqOK := httptest.NewRequest(http.MethodPost, "http://app.example/_fw/rpc/scorecard.echo", bytes.NewReader(validGzip))
		reqOK.Header.Set("Content-Type", "application/json")
		reqOK.Header.Set("Content-Encoding", "gzip")
		recOK := httptest.NewRecorder()
		payloadHandler.ServeHTTP(recOK, reqOK)
		if recOK.Code != http.StatusOK || !strings.Contains(recOK.Body.String(), `"echo:compressed-ok"`) {
			t.Fatalf("valid gzipped RPC failed: code=%d body=%s", recOK.Code, recOK.Body.String())
		}
	})

	// 8. Sanitized 500 error responses by default
	t.Run("08_Sanitized500ErrorsByDefault", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))
		loggedHandler := a.Handler(app.WithLogger(logger))

		for _, tc := range []struct {
			name   string
			path   string
			secret string
		}{
			{"internal_error", "/_fw/rpc/scorecard.boomErr", "super-secret-db-password"},
			{"handler_panic", "/_fw/rpc/scorecard.boomPanic", "secret-api-key-99999"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "http://app.example"+tc.path, strings.NewReader(`"trigger"`))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				loggedHandler.ServeHTTP(rec, req)

				if rec.Code != http.StatusInternalServerError {
					t.Fatalf("status = %d, want 500", rec.Code)
				}
				raw := rec.Body.String()
				for _, forbidden := range []string{tc.secret, "postgres://", "goroutine ", ".go:"} {
					if strings.Contains(raw, forbidden) {
						t.Errorf("500 response leaked %q to client: %s", forbidden, raw)
					}
				}
				var env map[string]string
				if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
					t.Fatalf("invalid JSON error response %q: %v", raw, err)
				}
				if env["code"] != "internal_error" || env["request_id"] == "" {
					t.Errorf("unexpected sanitized 500 envelope: %v", env)
				}
				if !strings.Contains(logBuf.String(), env["request_id"]) {
					t.Errorf("expected server log to correlate request_id %q", env["request_id"])
				}
			})
		}
	})

	// 9. Encrypted, revocable, HttpOnly+SameSite sessions by default
	t.Run("09_EncryptedRevocableSessionsByDefault", func(t *testing.T) {
		// auth.MemorySessionStore checks expiry against the real clock and has no
		// clock option, so the codec clock must track real time or the session
		// expires once the calendar passes a fixed date plus its lifetime.
		now := time.Now().UTC().Truncate(time.Second)
		secret := bytes.Repeat([]byte{0x5a}, 32)

		store := auth.NewMemorySessionStore[scorecardUser]()
		codec, err := auth.NewCookieCodec[scorecardUser](auth.CookieConfig{
			Secret: secret,
			Now:    func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("NewCookieCodec: %v", err)
		}
		codec.WithSessionStore(store)

		sess := auth.Session[scorecardUser]{
			ID: "sess-scorecard-01",
			User: scorecardUser{
				ID:    "usr-42",
				Email: "alice-confidential@example.com",
				Role:  "superadmin",
			},
			CSRFToken: "csrf-secret-token",
		}

		rec := httptest.NewRecorder()
		if err := codec.SetCookie(rec, sess); err != nil {
			t.Fatalf("SetCookie: %v", err)
		}
		cookies := rec.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("expected 1 cookie, got %d", len(cookies))
		}
		ck := cookies[0]

		if !ck.HttpOnly {
			t.Errorf("expected HttpOnly=true by default")
		}
		if !ck.Secure {
			t.Errorf("expected Secure=true by default")
		}
		if ck.SameSite != http.SameSiteLaxMode {
			t.Errorf("SameSite = %v, want SameSiteLaxMode", ck.SameSite)
		}
		if !strings.HasPrefix(ck.Value, "v2.") {
			t.Errorf("expected v2. AES-256-GCM cookie token, got %q", ck.Value)
		}

		// Plaintext secrets must not appear in raw or base64-decoded cookie value.
		for _, secretStr := range []string{"alice-confidential@example.com", "superadmin", "sess-scorecard-01"} {
			if strings.Contains(ck.Value, secretStr) {
				t.Errorf("raw cookie value leaked plaintext %q", secretStr)
			}
			if _, body, ok := strings.Cut(ck.Value, "."); ok {
				if dec, err := base64.RawURLEncoding.DecodeString(body); err == nil && strings.Contains(string(dec), secretStr) {
					t.Errorf("decoded cookie bytes leaked plaintext %q", secretStr)
				}
			}
		}

		// Tampering with AEAD ciphertext fails authentication.
		tampered := ck.Value[:len(ck.Value)-1] + "A"
		if tampered == ck.Value {
			tampered = ck.Value[:len(ck.Value)-1] + "B"
		}
		if _, err := codec.Decode(tampered); !errors.Is(err, auth.ErrInvalidSignature) {
			t.Errorf("tampered cookie Decode err = %v, want ErrInvalidSignature", err)
		}

		// Valid cookie authenticates before logout.
		authReq := httptest.NewRequest(http.MethodGet, "https://app.example/dashboard", nil)
		authReq.AddCookie(ck)
		gotSess, ok := codec.FromRequest(authReq)
		if !ok || gotSess.ID != sess.ID || gotSess.User.Email != sess.User.Email {
			t.Fatalf("FromRequest before logout = (%+v, %v), want valid session", gotSess, ok)
		}

		// Logout revokes the session in the store so replaying a stolen cookie fails immediately.
		logoutRec := httptest.NewRecorder()
		if err := codec.Logout(logoutRec, authReq); err != nil {
			t.Fatalf("Logout: %v", err)
		}
		replayReq := httptest.NewRequest(http.MethodGet, "https://app.example/dashboard", nil)
		replayReq.AddCookie(ck)
		if _, ok := codec.FromRequest(replayReq); ok {
			t.Fatalf("stolen session cookie accepted after Logout")
		}
		if _, err := codec.VerifyRequest(replayReq); !errors.Is(err, auth.ErrSessionRevoked) {
			t.Errorf("VerifyRequest after Logout err = %v, want ErrSessionRevoked", err)
		}
	})

	// 10. Lockout + IP fallback DoS resistance by default
	t.Run("10_LockoutAndIPFallbackDoSResistanceByDefault", func(t *testing.T) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		// Zero-value FullTablePolicy defaults to auth.LockoutFallbackIP.
		lo := auth.NewAccountLockout(auth.LockoutConfig{
			MaxAttempts: 3,
			MaxEntries:  4,
			IPRate:      0.5,
			IPBurst:     4,
			Now:         func() time.Time { return now },
		})

		attackerIP := "198.51.100.77"
		legitIP := "203.0.113.10"

		// Brute-force attempts lock the targeted victim account.
		for i := 0; i < 2; i++ {
			if locked, _ := lo.RecordFailureIP("victim@example.com", attackerIP); locked {
				t.Fatalf("victim locked prematurely on attempt %d", i+1)
			}
		}
		if locked, retry := lo.RecordFailureIP("victim@example.com", attackerIP); !locked || retry <= 0 {
			t.Fatalf("expected victim locked on attempt 3, got locked=%v retry=%v", locked, retry)
		}

		// Attacker saturates all remaining MaxEntries table slots with locked accounts.
		for i := 1; i <= 3; i++ {
			acct := "flood-" + strconv.Itoa(i) + "@example.com"
			for attempt := 0; attempt < 3; attempt++ {
				lo.RecordFailureIP(acct, attackerIP)
			}
		}
		if lo.Len() != 4 {
			t.Fatalf("expected saturated table Len=4, got %d", lo.Len())
		}

		// Table-fill flood must NEVER evict an actively locked account.
		for i := 0; i < 10; i++ {
			lo.RecordFailureIP("extra-flood-"+strconv.Itoa(i)+"@example.com", attackerIP)
		}
		if locked, retry := lo.Check("victim@example.com"); !locked || retry <= 0 {
			t.Fatalf("actively locked victim was evicted by table flood: locked=%v retry=%v", locked, retry)
		}

		// Flooding attacker IP is throttled on unknown accounts under saturation.
		if locked, retry := lo.CheckIP("untried-target@example.com", attackerIP); !locked || retry <= 0 {
			t.Fatalf("expected flooding attacker IP to be throttled, got locked=%v retry=%v", locked, retry)
		}

		// Untried legitimate user on a normal IP is NOT locked out (no global login DoS).
		if locked, retry := lo.CheckIP("legit-user@example.com", legitIP); locked || retry != 0 {
			t.Fatalf("legitimate untried user blocked by table-fill flood: locked=%v retry=%v", locked, retry)
		}
	})
}
