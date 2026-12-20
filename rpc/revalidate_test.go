//go:build !js || !wasm

package rpc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func waitFor(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	// Completion happens on client goroutines that expose no signal, so poll on a
	// ticker with a deadline.
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	timeout := time.After(2 * time.Second)
	for !cond() {
		select {
		case <-tick.C:
		case <-timeout:
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func TestRevalidateSanitizeAndDedup(t *testing.T) {
	ctx := rpc.WithRevalidateCollector(context.Background())
	rpc.Revalidate(ctx, "todos", " users ", "bad tag", "a,b", "c\r\nd", "todos", "item:1.2_3-4", "")
	rpc.Revalidate(ctx, "users", "reports")

	got := rpc.RevalidateTagsFromContext(ctx)
	want := []string{"todos", "users", "item:1.2_3-4", "reports"}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tag[%d]: expected %q, got %q (full: %v)", i, want[i], got[i], got)
		}
	}
}

func TestRevalidateHeaderEndToEndAutoInvalidation(t *testing.T) {
	reg := rpc.NewRegistry()
	getTodos := rpc.Query[struct{}, []string](reg, "todos.list", rpc.WithTags("todos"), rpc.WithStaleTime(time.Minute))
	addTodo := rpc.Action[string, string](reg, "todos.add")

	var serverTodos atomic.Int32
	rpc.Handle(reg, getTodos, func(_ context.Context, _ struct{}) ([]string, error) {
		n := serverTodos.Add(1)
		if n == 1 {
			return []string{"first"}, nil
		}
		return []string{"first", "second"}, nil
	})
	rpc.Handle(reg, addTodo, func(ctx context.Context, title string) (string, error) {
		rpc.Revalidate(ctx, "todos", "bad tag!", "todos")
		rpc.Revalidate(ctx, "summary")
		return title, nil
	})

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	// 1. Verify raw HTTP response emits X-FW-Revalidate header cleanly.
	rawBody, _ := json.Marshal("second")
	resp, err := http.Post(srv.URL+"/_fw/rpc/todos.add", "application/json", bytes.NewReader(rawBody))
	if err != nil {
		t.Fatalf("POST todos.add failed: %v", err)
	}
	resp.Body.Close()
	if got := resp.Header.Get(rpc.HeaderRevalidateTags); got != "todos,summary" {
		t.Fatalf("expected %s=%q, got %q", rpc.HeaderRevalidateTags, "todos,summary", got)
	}

	// 2. Verify Client with WithClientCache automatically invalidates tagged UseQuery!
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	cache := rpc.NewQueryCache()
	client := rpc.NewClient(rpc.WithClientCache(cache))

	ctx = rpc.WithBaseURL(ctx, srv.URL)
	ctx = rpc.WithClient(ctx, client)
	ctx = rpc.ProvideQueryCache(ctx, cache)

	// Reset count for clean assertions.
	serverTodos.Store(0)

	q := rpc.UseQueryStatic(ctx, getTodos, struct{}{}, rpc.WithQueryTags("todos"))

	waitFor(t, "initial query", func() bool {
		v, ok := q.Data(rx.Untracked())
		return ok && len(v) == 1 && v[0] == "first"
	})

	// Trigger action using ONLY client cache (omit cache from action ctx to prove WithClientCache works).
	actionCtx := rpc.WithClient(rpc.WithBaseURL(context.Background(), srv.URL), client)
	if _, err := addTodo.Call(actionCtx, "second"); err != nil {
		t.Fatalf("addTodo.Call failed: %v", err)
	}

	waitFor(t, "auto-refetch via X-FW-Revalidate", func() bool {
		v, ok := q.Data(rx.Untracked())
		return ok && len(v) == 2 && v[1] == "second"
	})
}

func TestRevalidateNoCacheIsSafeNoOp(t *testing.T) {
	reg := rpc.NewRegistry()
	ping := rpc.Action[struct{}, string](reg, "ping.rev")
	rpc.Handle(reg, ping, func(ctx context.Context, _ struct{}) (string, error) {
		rpc.Revalidate(ctx, "alpha", "beta")
		return "pong", nil
	})

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	ctx := rpc.WithBaseURL(context.Background(), srv.URL)
	out, err := ping.Call(ctx, struct{}{})
	if err != nil || out != "pong" {
		t.Fatalf("expected pong/nil, got %q/%v", out, err)
	}
}
