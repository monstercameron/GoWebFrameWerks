//go:build !js || !wasm

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCSPReportHandlerLegacyFormat(t *testing.T) {
	var got []CSPViolationReport
	h := CSPReportHandler(func(_ context.Context, rep CSPViolationReport) {
		got = append(got, rep)
	})

	payload := `{
		"csp-report": {
			"document-uri": "https://app.example.com/settings",
			"blocked-uri": "https://evil.example/tracker.js",
			"violated-directive": "script-src",
			"effective-directive": "script-src-elem",
			"original-policy": "default-src 'self'; script-src 'self'",
			"disposition": "enforce",
			"status-code": 200,
			"source-file": "https://app.example.com/main.js",
			"line-number": 42,
			"column-number": 11
		}
	}`

	req := httptest.NewRequest(http.MethodPost, "/_fw/csp-report", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/csp-report")
	req.Header.Set("X-Request-Id", "req-legacy-123")
	req.Header.Set("User-Agent", "TestBrowser/1.0")

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content, got %d (%s)", rec.Code, rec.Body.String())
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 report, got %d", len(got))
	}
	r := got[0]
	if r.DocumentURI != "https://app.example.com/settings" ||
		r.BlockedURI != "https://evil.example/tracker.js" ||
		r.ViolatedDirective != "script-src" ||
		r.EffectiveDirective != "script-src-elem" ||
		r.OriginalPolicy != "default-src 'self'; script-src 'self'" ||
		r.Disposition != "enforce" ||
		r.StatusCode != 200 ||
		r.SourceFile != "https://app.example.com/main.js" ||
		r.LineNumber != 42 ||
		r.ColumnNumber != 11 ||
		r.RequestID != "req-legacy-123" ||
		r.UserAgent != "TestBrowser/1.0" {
		t.Fatalf("unexpected parsed legacy report: %+v", r)
	}
}

func TestCSPReportHandlerReportingAPIv1(t *testing.T) {
	var got []CSPViolationReport
	h := CSPReportHandler(func(_ context.Context, rep CSPViolationReport) {
		got = append(got, rep)
	})

	payload := `[
		{
			"age": 10,
			"type": "deprecation",
			"url": "https://app.example.com/old",
			"user_agent": "Chrome/125",
			"body": {"id": "WebSQL"}
		},
		{
			"age": 5,
			"type": "csp-violation",
			"url": "https://app.example.com/dashboard",
			"user_agent": "EnvelopeUA/2.0",
			"body": {
				"documentURL": "https://app.example.com/dashboard",
				"blockedURL": "inline",
				"violatedDirective": "script-src",
				"effectiveDirective": "script-src",
				"originalPolicy": "default-src 'self'",
				"disposition": "report",
				"statusCode": 200,
				"sourceFile": "https://app.example.com/dashboard",
				"lineNumber": 9,
				"columnNumber": 3
			}
		},
		{
			"age": 2,
			"type": "csp-violation",
			"url": "https://app.example.com/fallback-doc",
			"user_agent": "EnvelopeUA/2.0",
			"body": {
				"blockedURI": "https://cdn.evil.test/img.png",
				"effectiveDirective": "img-src",
				"disposition": "enforce",
				"statusCode": 200
			}
		}
	]`

	req := httptest.NewRequest(http.MethodPost, "/_fw/csp-report", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/reports+json")
	req.Header.Set("X-Request-Id", "req-v1-999")

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content, got %d", rec.Code)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 csp-violation reports (skipping deprecation), got %d", len(got))
	}

	if got[0].DocumentURI != "https://app.example.com/dashboard" ||
		got[0].BlockedURI != "inline" ||
		got[0].ViolatedDirective != "script-src" ||
		got[0].EffectiveDirective != "script-src" ||
		got[0].Disposition != "report" ||
		got[0].LineNumber != 9 ||
		got[0].ColumnNumber != 3 ||
		got[0].RequestID != "req-v1-999" ||
		got[0].UserAgent != "EnvelopeUA/2.0" {
		t.Fatalf("unexpected report[0]: %+v", got[0])
	}

	if got[1].DocumentURI != "https://app.example.com/fallback-doc" ||
		got[1].BlockedURI != "https://cdn.evil.test/img.png" ||
		got[1].EffectiveDirective != "img-src" ||
		got[1].RequestID != "req-v1-999" {
		t.Fatalf("unexpected report[1]: %+v", got[1])
	}
}

func TestCSPReportHandlerContextRequestID(t *testing.T) {
	var got CSPViolationReport
	h := CSPReportHandler(func(_ context.Context, rep CSPViolationReport) {
		got = rep
	})

	req := httptest.NewRequest(http.MethodPost, "/_fw/csp-report", strings.NewReader(`{"csp-report":{"document-uri":"https://example.com"}}`))
	req = req.WithContext(context.WithValue(req.Context(), cspRequestIDContextKey{}, "ctx-req-42"))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rec.Code)
	}
	if got.RequestID != "ctx-req-42" {
		t.Fatalf("expected RequestID=ctx-req-42 from context, got %q", got.RequestID)
	}
}

func TestCSPReportHandlerMethodNotAllowed(t *testing.T) {
	called := false
	h := CSPReportHandler(func(_ context.Context, _ CSPViolationReport) {
		called = true
	})

	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodHead} {
		req := httptest.NewRequest(method, "/_fw/csp-report", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: expected 405, got %d", method, rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != http.MethodPost {
			t.Fatalf("%s: expected Allow=POST, got %q", method, allow)
		}
	}
	if called {
		t.Fatalf("onReport should not be called for non-POST methods")
	}
}

func TestCSPReportHandlerBodyTooLarge(t *testing.T) {
	called := false
	h := CSPReportHandler(func(_ context.Context, _ CSPViolationReport) {
		called = true
	})

	oversized := `{"csp-report":{"document-uri":"` + strings.Repeat("a", maxCSPReportBodyBytes+100) + `"}}`
	req := httptest.NewRequest(http.MethodPost, "/_fw/csp-report", strings.NewReader(oversized))
	req.Header.Set("Content-Type", "application/csp-report")

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 Request Entity Too Large, got %d", rec.Code)
	}
	if called {
		t.Fatalf("onReport should not be called on 413 overflow")
	}
}

func TestCSPReportHandlerMalformedAndNilCallback(t *testing.T) {
	called := false
	h := CSPReportHandler(func(_ context.Context, _ CSPViolationReport) {
		called = true
	})

	badPayloads := []string{
		"",
		"   ",
		"not-json",
		`{"other": {}}`,
		`[{"type":"csp-violation","body":"not-an-object"}]`,
		`12345`,
	}
	for _, body := range badPayloads {
		req := httptest.NewRequest(http.MethodPost, "/_fw/csp-report", strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %q: expected 400, got %d", body, rec.Code)
		}
	}
	if called {
		t.Fatalf("onReport should not be called for malformed bodies")
	}

	// Nil callback is safe and returns 204.
	nilHandler := CSPReportHandler(nil)
	req := httptest.NewRequest(http.MethodPost, "/_fw/csp-report", strings.NewReader(`{"csp-report":{"blocked-uri":"inline"}}`))
	rec := httptest.NewRecorder()
	nilHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 with nil callback, got %d", rec.Code)
	}
}
