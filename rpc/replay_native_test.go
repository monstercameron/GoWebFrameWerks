//go:build !js || !wasm

package rpc_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rpc/replaytest"
)

func TestMemoryReplayStoreConformance(t *testing.T) {
	replaytest.Conformance(t,
		func(t *testing.T) rpc.ReplayStore { return rpc.NewMemoryReplayStore() },
		// The in-memory store has no durable restart; reusing the handle is the closest equivalent.
		func(t *testing.T, s rpc.ReplayStore) rpc.ReplayStore { return s },
	)
}

func TestReplayKeyDigest(t *testing.T) {
	base := rpc.ReplayKey{Application: "a", Tenant: "t", Subject: "s", OperationID: "o"}
	tests := []struct {
		name string
		key  rpc.ReplayKey
		same bool
	}{
		{"identical", base, true},
		{"subject differs", rpc.ReplayKey{Application: "a", Tenant: "t", Subject: "s2", OperationID: "o"}, false},
		{"field boundary shifted", rpc.ReplayKey{Application: "at", Tenant: "", Subject: "s", OperationID: "o"}, false},
		{"delegation differs", rpc.ReplayKey{Application: "a", Tenant: "t", Subject: "s", Delegation: "agent", OperationID: "o"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.key.Digest() == base.Digest(); got != tc.same {
				t.Fatalf("digest equal got %v, want %v", got, tc.same)
			}
		})
	}
}

func TestReplayResultAuthorizes(t *testing.T) {
	g, a := rpc.ReplayDigest([]byte("g")), rpc.ReplayDigest([]byte("a"))
	now := time.Now()
	r := rpc.ReplayResult{GrantDigest: g, ApprovalDigest: a, ExpiresAt: now.Add(time.Hour)}
	tests := []struct {
		name string
		r    rpc.ReplayResult
		g, a [32]byte
		want bool
	}{
		{"match", r, g, a, true},
		{"grant changed", r, rpc.ReplayDigest([]byte("g2")), a, false},
		{"approval changed", r, g, rpc.ReplayDigest([]byte("a2")), false},
		{"expired", rpc.ReplayResult{GrantDigest: g, ApprovalDigest: a, ExpiresAt: now.Add(-time.Second)}, g, a, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.r.Authorizes(tc.g, tc.a, now); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func replayTestOptions(grant *[32]byte) rpc.ReplayOptions {
	return rpc.ReplayOptions{
		Scope: func(_ context.Context, call *rpc.Call, in any) (rpc.ReplayScope, bool) {
			id := call.Headers.Get("Idempotency-Key")
			if id == "" {
				return rpc.ReplayScope{}, false
			}
			return rpc.ReplayScope{
				Key:         rpc.ReplayKey{Application: "app", Subject: call.Headers.Get("X-Subject"), Method: call.Name, OperationID: id},
				Payload:     []byte(in.(string)),
				GrantDigest: *grant,
			}, true
		},
		Encode: func(out any) ([]byte, error) { return []byte(out.(string)), nil },
		Decode: func(_ uint32, b []byte) (any, error) { return string(b), nil },
	}
}

func replayCall(subject string) *rpc.Call {
	h := http.Header{}
	h.Set("Idempotency-Key", "k1")
	h.Set("X-Subject", subject)
	return &rpc.Call{Name: "charge", Headers: h}
}

func TestReplayMiddleware(t *testing.T) {
	var grant [32]byte
	var runs atomic.Int32
	h := rpc.ReplayMiddleware(rpc.NewMemoryReplayStore(), replayTestOptions(&grant))(func(_ context.Context, _ *rpc.Call, in any) (any, error) {
		runs.Add(1)
		return "done:" + in.(string), nil
	})
	ctx := context.Background()

	if got, err := h(ctx, replayCall("alice"), "10"); err != nil || got != "done:10" {
		t.Fatalf("first call got (%v, %v), want done:10", got, err)
	}
	if got, err := h(ctx, replayCall("alice"), "10"); err != nil || got != "done:10" {
		t.Fatalf("replay got (%v, %v), want done:10", got, err)
	}
	if runs.Load() != 1 {
		t.Fatalf("handler runs got %v, want 1", runs.Load())
	}
	var se *rpc.StatusError
	if _, err := h(ctx, replayCall("alice"), "11"); !errors.As(err, &se) || se.Status != http.StatusConflict {
		t.Fatalf("changed payload err got %v, want 409", err)
	}
	grant[0] = 1 // access changed
	if _, err := h(ctx, replayCall("alice"), "10"); !errors.As(err, &se) || se.Status != http.StatusConflict || !strings.Contains(se.Message, "not available") {
		t.Fatalf("replay after grant change err got %v, want 409", err)
	}
	if runs.Load() != 1 {
		t.Fatalf("handler runs got %v, want 1", runs.Load())
	}
	grant[0] = 0
	if got, err := h(ctx, replayCall("bob"), "10"); err != nil || got != "done:10" || runs.Load() != 2 {
		t.Fatalf("other subject got (%v, %v) runs %v, want fresh run", got, err, runs.Load())
	}
}

func TestReplayMiddlewareRollsBackFailure(t *testing.T) {
	var grant [32]byte
	var runs atomic.Int32
	h := rpc.ReplayMiddleware(rpc.NewMemoryReplayStore(), replayTestOptions(&grant))(func(context.Context, *rpc.Call, any) (any, error) {
		if runs.Add(1) == 1 {
			return nil, errors.New("transient")
		}
		return "ok", nil
	})
	if _, err := h(context.Background(), replayCall("alice"), "p"); err == nil {
		t.Fatal("first call err got nil, want failure")
	}
	if got, err := h(context.Background(), replayCall("alice"), "p"); err != nil || got != "ok" {
		t.Fatalf("retry got (%v, %v), want ok", got, err)
	}
}

func TestReplayMiddlewareRejectsNilConfig(t *testing.T) {
	var grant [32]byte
	tests := []struct {
		name  string
		store rpc.ReplayStore
		mut   func(*rpc.ReplayOptions)
	}{
		{"nil store", nil, func(*rpc.ReplayOptions) {}},
		{"nil Scope", rpc.NewMemoryReplayStore(), func(o *rpc.ReplayOptions) { o.Scope = nil }},
		{"nil Encode", rpc.NewMemoryReplayStore(), func(o *rpc.ReplayOptions) { o.Encode = nil }},
		{"nil Decode", rpc.NewMemoryReplayStore(), func(o *rpc.ReplayOptions) { o.Decode = nil }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := replayTestOptions(&grant)
			tc.mut(&opts)
			defer func() {
				if recover() == nil {
					t.Fatal("ReplayMiddleware() did not panic")
				}
			}()
			rpc.ReplayMiddleware(tc.store, opts)
		})
	}
}

func TestReplayMiddlewareKeepsErrorCode(t *testing.T) {
	var grant [32]byte
	var runs atomic.Int32
	h := rpc.ReplayMiddleware(rpc.NewMemoryReplayStore(), replayTestOptions(&grant))(func(context.Context, *rpc.Call, any) (any, error) {
		runs.Add(1)
		return nil, &rpc.StatusError{Status: http.StatusUnprocessableEntity, Code: "FW-TEST-CODE", Message: "bad"}
	})
	for i := 0; i < 2; i++ {
		var se *rpc.StatusError
		_, err := h(context.Background(), replayCall("alice"), "p")
		if !errors.As(err, &se) || se.Code != "FW-TEST-CODE" || se.Status != http.StatusUnprocessableEntity {
			t.Fatalf("call %d err got %v, want original code and status", i, err)
		}
	}
	if runs.Load() != 1 {
		t.Fatalf("handler runs got %v, want 1", runs.Load())
	}
}
