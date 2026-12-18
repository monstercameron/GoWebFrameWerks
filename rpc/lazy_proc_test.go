package rpc

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestLazyQueryDefersInitUntilFirstUse(t *testing.T) {
	reg := NewRegistry()
	var initCalls atomic.Int32

	lq := NewLazyQuery(func() *QueryDef[string, string] {
		initCalls.Add(1)
		return Query[string, string](reg, "lazy.greet")
	})

	if lq.Initialized() {
		t.Fatalf("expected LazyQuery to start uninitialized")
	}
	if initCalls.Load() != 0 {
		t.Fatalf("expected 0 init calls before use, got %d", initCalls.Load())
	}
	if len(reg.RPCNames()) != 0 {
		t.Fatalf("expected registry empty before lazy init, got %v", reg.RPCNames())
	}

	ctx := WithTransport(context.Background(), func(_ context.Context, name string, kind ProcedureKind, _ Codec, in any, outPtr any) error {
		if name != "lazy.greet" || kind != KindQuery {
			t.Fatalf("unexpected call: %s (%v)", name, kind)
		}
		*(outPtr.(*string)) = "hello " + in.(string)
		return nil
	})

	client := NewClient()
	got, err := lq.Call(ctx, client, "world")
	if err != nil {
		t.Fatalf("LazyQuery.Call failed: %v", err)
	}
	if got != "hello world" {
		t.Fatalf("got %q, want %q", got, "hello world")
	}
	if !lq.Initialized() {
		t.Fatalf("expected LazyQuery to be initialized after Call")
	}
	if initCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 init call, got %d", initCalls.Load())
	}

	// Second Call and Def reuse the initialized definition.
	got2, err := lq.Call(ctx, client, "again")
	if err != nil {
		t.Fatalf("second LazyQuery.Call failed: %v", err)
	}
	if got2 != "hello again" {
		t.Fatalf("got %q, want %q", got2, "hello again")
	}
	if def := lq.Def(); def == nil || def.Name() != "lazy.greet" {
		t.Fatalf("unexpected Def: %+v", def)
	}
	if initCalls.Load() != 1 {
		t.Fatalf("expected init to stay at 1, got %d", initCalls.Load())
	}
}

func TestLazyQueryConcurrentDefAndCall(t *testing.T) {
	reg := NewRegistry()
	var initCalls atomic.Int32
	var preloadCalls atomic.Int32

	lq := NewLazyQuery(func() *QueryDef[int, int] {
		initCalls.Add(1)
		return Query[int, int](reg, "lazy.double")
	}, WithLazyPreloadChunk(func(context.Context) error {
		preloadCalls.Add(1)
		return nil
	}))

	ctx := WithTransport(context.Background(), func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
		*(outPtr.(*int)) = in.(int) * 2
		return nil
	})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(v int) {
			defer wg.Done()
			got, err := lq.Call(ctx, nil, v)
			if err != nil {
				t.Errorf("concurrent Call(%d) failed: %v", v, err)
				return
			}
			if got != v*2 {
				t.Errorf("concurrent Call(%d) = %d, want %d", v, got, v*2)
			}
			_ = lq.Def()
		}(i)
	}
	wg.Wait()

	if initCalls.Load() != 1 {
		t.Fatalf("expected 1 init call under contention, got %d", initCalls.Load())
	}
	if preloadCalls.Load() != 1 {
		t.Fatalf("expected 1 preload call under contention, got %d", preloadCalls.Load())
	}
}

func TestLazyActionPreloadRetryAndLifecycle(t *testing.T) {
	reg := NewRegistry()
	var initCalls atomic.Int32
	var preloadCalls atomic.Int32
	var order []string
	failOnce := true
	chunkErr := errors.New("chunk offline")

	la := NewLazyAction(func() *ActionDef[string, int] {
		initCalls.Add(1)
		order = append(order, "init")
		return Action[string, int](reg, "lazy.save")
	}, WithLazyPreloadChunk(func(context.Context) error {
		preloadCalls.Add(1)
		order = append(order, "preload")
		if failOnce {
			failOnce = false
			return chunkErr
		}
		return nil
	}))

	ctx := WithTransport(context.Background(), func(_ context.Context, name string, kind ProcedureKind, _ Codec, in any, outPtr any) error {
		if name != "lazy.save" || kind != KindAction {
			t.Fatalf("unexpected call: %s (%v)", name, kind)
		}
		order = append(order, "call")
		*(outPtr.(*int)) = len(in.(string))
		return nil
	})

	// First Call fails during preload; action must remain uninitialized.
	if _, err := la.Call(ctx, nil, "abc"); !errors.Is(err, chunkErr) {
		t.Fatalf("expected chunkErr, got %v", err)
	}
	if la.Initialized() {
		t.Fatalf("expected LazyAction to remain uninitialized after preload error")
	}
	if initCalls.Load() != 0 {
		t.Fatalf("expected 0 init calls after preload error, got %d", initCalls.Load())
	}

	// Second Call retries preload, initializes, and invokes the action in order.
	n, err := la.Call(ctx, NewClient(), "hello")
	if err != nil {
		t.Fatalf("LazyAction.Call failed: %v", err)
	}
	if n != 5 {
		t.Fatalf("got %d, want 5", n)
	}
	if !la.Initialized() {
		t.Fatalf("expected LazyAction to be initialized")
	}
	if preloadCalls.Load() != 2 || initCalls.Load() != 1 {
		t.Fatalf("unexpected counts: preload=%d init=%d", preloadCalls.Load(), initCalls.Load())
	}
	wantOrder := []string{"preload", "preload", "init", "call"}
	if len(order) != len(wantOrder) {
		t.Fatalf("order mismatch: got %v want %v", order, wantOrder)
	}
	for i := range wantOrder {
		if order[i] != wantOrder[i] {
			t.Fatalf("order[%d]: got %q want %q", i, order[i], wantOrder[i])
		}
	}

	// Third Call skips both preload and init.
	if _, err := la.Call(ctx, nil, "go"); err != nil {
		t.Fatalf("third LazyAction.Call failed: %v", err)
	}
	if preloadCalls.Load() != 2 || initCalls.Load() != 1 {
		t.Fatalf("expected cached preload/init, got preload=%d init=%d", preloadCalls.Load(), initCalls.Load())
	}
}

func TestLazyNilGuards(t *testing.T) {
	var nilQ *LazyQuery[string, string]
	if nilQ.Initialized() || nilQ.Def() != nil {
		t.Fatalf("nil LazyQuery should report uninitialized and nil Def")
	}
	if _, err := nilQ.Call(context.Background(), nil, "x"); err == nil {
		t.Fatalf("expected error calling nil LazyQuery")
	}

	emptyQ := NewLazyQuery[string, string](nil)
	if _, err := emptyQ.Call(context.Background(), nil, "x"); err == nil {
		t.Fatalf("expected error calling LazyQuery with nil init")
	}

	var nilA *LazyAction[string, string]
	if nilA.Initialized() || nilA.Def() != nil {
		t.Fatalf("nil LazyAction should report uninitialized and nil Def")
	}
	if _, err := nilA.Call(context.Background(), nil, "x"); err == nil {
		t.Fatalf("expected error calling nil LazyAction")
	}

	emptyA := NewLazyAction[string, string](nil)
	if _, err := emptyA.Call(context.Background(), nil, "x"); err == nil {
		t.Fatalf("expected error calling LazyAction with nil init")
	}
}
