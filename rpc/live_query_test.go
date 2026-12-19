//go:build !js || !wasm

package rpc_test

import (
	"context"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUseLiveQueryFoldsDeltasAndSyncsQueryCache(t *testing.T) {
	type Delta struct {
		Add int `json:"add"`
	}

	reg := rpc.NewRegistry()
	countQuery := rpc.Query[string, int](reg, "counter.get", rpc.WithStaleTime(time.Minute), rpc.WithTags("counter"))
	countStream := rpc.Stream[string, Delta](reg, "counter.stream")

	var queryCalls atomic.Int32
	rpc.Handle(reg, countQuery, func(_ context.Context, _ string) (int, error) {
		queryCalls.Add(1)
		return 10, nil
	})

	gate := make(chan int, 4)
	rpc.HandleStream(reg, countStream, func(ctx context.Context, _ string, sw *rpc.StreamWriter[Delta]) error {
		for {
			select {
			case <-ctx.Done():
				return nil
			case add := <-gate:
				if err := sw.Send(Delta{Add: add}); err != nil {
					return err
				}
			}
		}
	})

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	ctx, owner := rx.NewRootContext(context.Background())
	cache := rpc.NewQueryCache()
	client := rpc.NewClient(rpc.WithClientCache(cache))

	ctx = rpc.WithBaseURL(ctx, srv.URL)
	ctx = rpc.ProvideQueryCache(ctx, cache)

	live := rpc.UseLiveQuery(
		ctx,
		countQuery,
		countStream,
		"room-1",
		func(cur int, d Delta) int { return cur + d.Add },
		rpc.WithLiveTags("counter"),
		rpc.WithLiveClient(client),
	)

	waitFor(t, "initial live query data", func() bool {
		v, ok := live.Data(rx.Untracked())
		return ok && v == 10
	})

	gate <- 5
	waitFor(t, "first delta folded", func() bool {
		v, ok := live.Data(rx.Untracked())
		return ok && v == 15 && live.IsConnected(rx.Untracked())
	})

	gate <- 7
	waitFor(t, "second delta folded", func() bool {
		v, ok := live.Data(rx.Untracked())
		return ok && v == 22
	})

	// Sibling QueryCache reader should see the updated live value without hitting server again.
	callsBefore := queryCalls.Load()
	sibVal, err := countQuery.Call(ctx, "room-1")
	if err != nil {
		t.Fatalf("sibling countQuery.Call failed: %v", err)
	}
	if sibVal != 22 {
		t.Fatalf("expected sibling cache reader to observe 22, got %d", sibVal)
	}
	if queryCalls.Load() != callsBefore {
		t.Fatalf("expected sibling read to hit QueryCache (calls %d -> %d)", callsBefore, queryCalls.Load())
	}

	// Disposing the owner must close the stream and mark Connected false.
	owner.Dispose()
	waitFor(t, "disconnected on owner dispose", func() bool {
		return !live.IsConnected(rx.Untracked())
	})
}

func TestUseLiveQueryRefetchAndTagInvalidation(t *testing.T) {
	type Delta struct {
		Set int `json:"set"`
	}

	reg := rpc.NewRegistry()
	valQuery := rpc.Query[struct{}, int](reg, "live.val", rpc.WithStaleTime(time.Minute))
	valStream := rpc.Stream[struct{}, Delta](reg, "live.val.stream")

	var snapshot atomic.Int32
	snapshot.Store(1)
	rpc.Handle(reg, valQuery, func(_ context.Context, _ struct{}) (int, error) {
		return int(snapshot.Load()), nil
	})
	rpc.HandleStream(reg, valStream, func(ctx context.Context, _ struct{}, _ *rpc.StreamWriter[Delta]) error {
		<-ctx.Done()
		return nil
	})

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	cache := rpc.NewQueryCache()

	ctx = rpc.WithBaseURL(ctx, srv.URL)
	ctx = rpc.ProvideQueryCache(ctx, cache)

	live := rpc.UseLiveQuery(
		ctx,
		valQuery,
		valStream,
		struct{}{},
		func(_ int, d Delta) int { return d.Set },
		rpc.WithLiveTags("live-tag"),
	)

	waitFor(t, "initial snapshot 1", func() bool {
		v, ok := live.Data(rx.Untracked())
		return ok && v == 1
	})

	snapshot.Store(42)
	cache.InvalidateTags("live-tag")
	waitFor(t, "snapshot refreshed to 42 via tag invalidation", func() bool {
		v, ok := live.Data(rx.Untracked())
		return ok && v == 42
	})

	snapshot.Store(99)
	live.Refetch()
	waitFor(t, "snapshot refreshed to 99 via Refetch", func() bool {
		v, ok := live.Data(rx.Untracked())
		return ok && v == 99
	})
}
