//go:build !js || !wasm

package rpc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// bugfixIssue9Registry registers one query whose handler sets a response
// header and then fails with the given error, counting handler calls.
func bugfixIssue9Registry(t *testing.T, calls *int, fail error) http.Handler {
	t.Helper()
	reg := NewRegistry()
	proc := Query[string, string](reg, "bugfix.issue9", AllowGET())
	Handle(reg, proc, func(ctx context.Context, in string) (string, error) {
		*calls++
		if err := ResponseHeader(ctx, "Retry-After", "7"); err != nil {
			return "", err
		}
		return "", fail
	})
	return reg.HTTPHandler()
}

// TestBugfixIssue9StatusErrorKeepsBufferedHeaders covers #9 item 4: headers set
// by a handler before it returns a StatusError must reach the error response.
func TestBugfixIssue9StatusErrorKeepsBufferedHeaders(t *testing.T) {
	calls := 0
	h := bugfixIssue9Registry(t, &calls, Error(http.StatusTooManyRequests, "RATE", "slow down"))
	req := httptest.NewRequest(http.MethodPost, "/_fw/rpc/bugfix.issue9", strings.NewReader(`""`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status got %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	if got := rec.Header().Get("Retry-After"); got != "7" {
		t.Fatalf("Retry-After got %q, want %q", got, "7")
	}
}

// TestBugfixIssue9MalformedQueryRejected covers #9 item 5: a GET with an
// unparsable query string is a 400 and never reaches the handler.
func TestBugfixIssue9MalformedQueryRejected(t *testing.T) {
	calls := 0
	h := bugfixIssue9Registry(t, &calls, nil)
	req := httptest.NewRequest(http.MethodGet, "/_fw/rpc/bugfix.issue9?in=%ZZ", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status got %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if calls != 0 {
		t.Fatalf("handler calls got %d, want 0", calls)
	}
}

// TestBugfixIssue9FlushCacheControlReplaces covers #9 item 10: a buffered
// Cache-Control replaces the default on the destination instead of joining it.
func TestBugfixIssue9FlushCacheControlReplaces(t *testing.T) {
	buf := NewSSRHeaderBuffer()
	ctx := WithSSRHeaders(context.Background(), buf, "example.test")
	if err := ResponseHeader(ctx, "Cache-Control", "public, max-age=60"); err != nil {
		t.Fatalf("ResponseHeader: %v", err)
	}
	dst := http.Header{}
	dst.Set("Cache-Control", "no-store")
	buf.FlushTo(dst)

	want := []string{"public, max-age=60"}
	if got := dst.Values("Cache-Control"); !reflect.DeepEqual(got, want) {
		t.Fatalf("Cache-Control values got %q, want %q", got, want)
	}
}
