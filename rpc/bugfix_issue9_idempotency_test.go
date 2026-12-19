//go:build !js || !wasm

package rpc

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// TestBugfixIssue9IdempotencyReplayRules covers #9 items 7 and 8: a 401, 403 or
// 409 response must not be cached under the Idempotency-Key, so a retry with
// the same key reaches the handler again.
func TestBugfixIssue9IdempotencyReplayRules(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   int
	}{
		{name: "unauthorized not cached", status: http.StatusUnauthorized, want: 2},
		{name: "forbidden not cached", status: http.StatusForbidden, want: 2},
		{name: "conflict not cached", status: http.StatusConflict, want: 2},
		{name: "bad request cached", status: http.StatusBadRequest, want: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			next := func(context.Context, *Call, any) (any, error) {
				calls++
				if calls == 1 {
					return nil, &StatusError{Status: tc.status, Code: "X", Message: "first"}
				}
				return "ok", nil
			}
			mw := IdempotencyMiddleware(NewMemoryIdempotencyStore(), time.Minute)(next)
			call := &Call{Name: "bugfix.issue9", Headers: http.Header{"Idempotency-Key": {"key-1"}}}
			_, _ = mw(context.Background(), call, nil)
			_, _ = mw(context.Background(), call, nil)
			if calls != tc.want {
				t.Fatalf("handler calls got %d, want %d", calls, tc.want)
			}
		})
	}
}
