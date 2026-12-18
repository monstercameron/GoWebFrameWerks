//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func parseJSONLogRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var records []map[string]any
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("failed to decode JSON log line %q: %v", line, err)
		}
		records = append(records, rec)
	}
	return records
}

func TestStructuredLoggingSecurityAndOperationalEvents(t *testing.T) {
	reg := NewRegistry()

	echoProc := Query[string, string](reg, "log.echo", WithMaxBodyBytes(32), AllowGET(), MaxGETBytes(16))
	errProc := Action[string, string](reg, "log.err")
	panicProc := Action[string, string](reg, "log.panic")
	panicErrProc := Action[string, string](reg, "log.panicErr")
	statusProc := Action[string, string](reg, "log.status")
	uploadProc := UploadProc[string](reg, "log.upload", WithMaxBodyBytes(64))

	Handle(reg, echoProc, func(_ context.Context, in string) (string, error) {
		return in, nil
	})
	Handle(reg, errProc, func(_ context.Context, _ string) (string, error) {
		return "", errors.New("boom db failure")
	})
	Handle(reg, panicProc, func(_ context.Context, _ string) (string, error) {
		panic("unexpected string panic")
	})
	Handle(reg, panicErrProc, func(_ context.Context, _ string) (string, error) {
		panic(errors.New("unexpected error panic"))
	})
	Handle(reg, statusProc, func(_ context.Context, in string) (string, error) {
		switch in {
		case "429":
			return "", &StatusError{Status: http.StatusTooManyRequests, Code: "rate_limited", Message: "too many requests"}
		case "503":
			return "", &StatusError{Status: http.StatusServiceUnavailable, Code: "service_unavailable", Message: "overloaded"}
		case "426":
			return "", &StatusError{Status: http.StatusUpgradeRequired, Code: string(errcode.HydrateVersionSkew), Message: "upgrade required"}
		default:
			return in, nil
		}
	})
	HandleUpload(reg, uploadProc, func(_ context.Context, f UploadedFile) (string, error) {
		return f.Filename, nil
	})

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	handler := reg.HTTPHandler(
		WithLogger(logger),
		WithErrorLogger(nil),
	)

	t.Run("csrf rejected post with correlation id", func(t *testing.T) {
		buf.Reset()
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/log.echo", strings.NewReader(`"hi"`))
		req.Host = "app.example.com"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("X-FW-Correlation-ID", "corr-csrf-123")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}

		logs := parseJSONLogRecords(t, &buf)
		if len(logs) != 1 {
			t.Fatalf("log count = %d, want 1 (%s)", len(logs), buf.String())
		}
		ev := logs[0]
		if ev["level"] != "WARN" || ev["event"] != "csrf_rejected" || ev["code"] != string(errcode.RPCCSRF) ||
			ev["procedure"] != "log.echo" || ev["request_id"] != "corr-csrf-123" ||
			ev["origin"] != "https://evil.example" || ev["sec_fetch_site"] != "cross-site" {
			t.Fatalf("unexpected csrf log record: %#v", ev)
		}
	})

	t.Run("csrf rejected get with request id", func(t *testing.T) {
		buf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/_fw/rpc/log.echo?in=%22hi%22", nil)
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("X-FW-Request-ID", "req-get-csrf-1")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}

		logs := parseJSONLogRecords(t, &buf)
		if len(logs) != 1 {
			t.Fatalf("log count = %d, want 1", len(logs))
		}
		ev := logs[0]
		if ev["event"] != "csrf_rejected" || ev["code"] != string(errcode.RPCCSRF) ||
			ev["procedure"] != "log.echo" || ev["request_id"] != "req-get-csrf-1" {
			t.Fatalf("unexpected get csrf log record: %#v", ev)
		}
	})

	t.Run("payload too large post", func(t *testing.T) {
		buf.Reset()
		oversized := `"` + strings.Repeat("a", 64) + `"`
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/log.echo", strings.NewReader(oversized))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-FW-Correlation-ID", "corr-big-456")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}

		logs := parseJSONLogRecords(t, &buf)
		if len(logs) != 1 {
			t.Fatalf("log count = %d, want 1", len(logs))
		}
		ev := logs[0]
		if ev["level"] != "WARN" || ev["event"] != "payload_too_large" ||
			ev["code"] != string(errcode.RPCTooLarge) || ev["procedure"] != "log.echo" ||
			ev["request_id"] != "corr-big-456" {
			t.Fatalf("unexpected payload_too_large log record: %#v", ev)
		}
	})

	t.Run("payload too large get", func(t *testing.T) {
		buf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/_fw/rpc/log.echo?in="+strings.Repeat("x", 32), nil)
		req.Header.Set("X-FW-Request-ID", "req-big-get")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}

		logs := parseJSONLogRecords(t, &buf)
		if len(logs) != 1 || logs[0]["event"] != "payload_too_large" || logs[0]["request_id"] != "req-big-get" {
			t.Fatalf("unexpected get payload_too_large log record: %#v", logs)
		}
	})

	t.Run("payload too large upload", func(t *testing.T) {
		buf.Reset()
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, err := mw.CreateFormFile("file", "big.txt")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(fw, strings.Repeat("z", 128))
		_ = mw.Close()

		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/log.upload", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-FW-Correlation-ID", "corr-upload-big")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}

		logs := parseJSONLogRecords(t, &buf)
		if len(logs) != 1 {
			t.Fatalf("log count = %d, want 1", len(logs))
		}
		ev := logs[0]
		if ev["event"] != "payload_too_large" || ev["code"] != string(errcode.RPCTooLarge) ||
			ev["procedure"] != "log.upload" || ev["request_id"] != "corr-upload-big" {
			t.Fatalf("unexpected upload payload_too_large log record: %#v", ev)
		}
	})

	t.Run("rate limit and concurrency shedding", func(t *testing.T) {
		for _, tc := range []struct {
			input  string
			status int
		}{
			{"429", http.StatusTooManyRequests},
			{"503", http.StatusServiceUnavailable},
		} {
			buf.Reset()
			req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/log.status", strings.NewReader(`"`+tc.input+`"`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-FW-Correlation-ID", "corr-rl-"+tc.input)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("input=%s status = %d, want %d", tc.input, rec.Code, tc.status)
			}

			logs := parseJSONLogRecords(t, &buf)
			if len(logs) != 1 {
				t.Fatalf("log count = %d, want 1", len(logs))
			}
			ev := logs[0]
			if ev["level"] != "WARN" || ev["event"] != "rate_limited" ||
				ev["procedure"] != "log.status" || ev["request_id"] != "corr-rl-"+tc.input {
				t.Fatalf("unexpected rate_limited log record: %#v", ev)
			}
		}
	})

	t.Run("build skew rejected 426", func(t *testing.T) {
		buf.Reset()
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/log.status", strings.NewReader(`"426"`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-FW-Correlation-ID", "corr-skew-426")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUpgradeRequired {
			t.Fatalf("status = %d, want 426", rec.Code)
		}

		logs := parseJSONLogRecords(t, &buf)
		if len(logs) != 1 {
			t.Fatalf("log count = %d, want 1", len(logs))
		}
		ev := logs[0]
		if ev["level"] != "INFO" || ev["event"] != "build_skew_rejected" ||
			ev["code"] != string(errcode.HydrateVersionSkew) || ev["procedure"] != "log.status" ||
			ev["request_id"] != "corr-skew-426" {
			t.Fatalf("unexpected build_skew_rejected log record: %#v", ev)
		}
	})

	t.Run("internal 500 error", func(t *testing.T) {
		buf.Reset()
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/log.err", strings.NewReader(`""`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-FW-Correlation-ID", "corr-err-500")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", rec.Code)
		}

		logs := parseJSONLogRecords(t, &buf)
		if len(logs) != 1 {
			t.Fatalf("log count = %d, want 1", len(logs))
		}
		ev := logs[0]
		if ev["level"] != "ERROR" || ev["event"] != "rpc_error" ||
			ev["code"] != string(errcode.RPCInternal) || ev["procedure"] != "log.err" ||
			ev["request_id"] != "corr-err-500" || ev["error"] != "boom db failure" {
			t.Fatalf("unexpected rpc_error log record: %#v", ev)
		}
	})

	t.Run("recovered panic logs rpc_panic", func(t *testing.T) {
		for _, tc := range []struct {
			proc string
			id   string
		}{
			{"log.panic", "corr-panic-str"},
			{"log.panicErr", "corr-panic-err"},
		} {
			buf.Reset()
			req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/"+tc.proc, strings.NewReader(`""`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-FW-Correlation-ID", tc.id)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("proc=%s status = %d, want 500", tc.proc, rec.Code)
			}

			logs := parseJSONLogRecords(t, &buf)
			if len(logs) != 1 {
				t.Fatalf("proc=%s log count = %d, want 1", tc.proc, len(logs))
			}
			ev := logs[0]
			if ev["level"] != "ERROR" || ev["event"] != "rpc_panic" ||
				ev["code"] != string(errcode.RPCInternal) || ev["procedure"] != tc.proc ||
				ev["request_id"] != tc.id {
				t.Fatalf("proc=%s unexpected rpc_panic log record: %#v", tc.proc, ev)
			}
		}
	})

	t.Run("crlf correlation id is rejected and replaced", func(t *testing.T) {
		buf.Reset()
		req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/log.err", strings.NewReader(`""`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-FW-Correlation-ID", "bad\r\ninjected")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)
		logs := parseJSONLogRecords(t, &buf)
		if len(logs) != 1 {
			t.Fatalf("log count = %d, want 1", len(logs))
		}
		gotID, _ := logs[0]["request_id"].(string)
		if !strings.HasPrefix(gotID, "req-") {
			t.Fatalf("expected generated req-* id for invalid correlation header, got %q", gotID)
		}
	})
}
