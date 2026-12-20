//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func newQueryMutationTestCtx(t *testing.T, cache *QueryCache, transport TransportFunc) (context.Context, *rx.Owner) {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	if cache != nil {
		ctx = ProvideQueryCache(ctx, cache)
	}
	if transport != nil {
		ctx = WithTransport(ctx, transport)
	}
	t.Cleanup(func() {
		owner.Dispose()
	})
	return ctx, owner
}

func waitForCondition(t *testing.T, msg string, cond func() bool) {
	t.Helper()
	// Completion happens on resource goroutines that expose no signal, so poll
	// on a ticker with a deadline (fake time inside a synctest bubble).
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	timeout := time.After(2 * time.Second)
	for !cond() {
		select {
		case <-tick.C:
		case <-timeout:
			t.Fatalf("timed out waiting for: %s", msg)
		}
	}
}

func TestUseQueryInitialLoadAndRefetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRegistry()
		listTasks := Query[string, []string](reg, "qm.listTasks", WithStaleTime(time.Minute))

		var calls atomic.Int32
		started := make(chan struct{}, 4)
		release := make(chan struct{})

		cache := NewQueryCache()
		ctx, _ := newQueryMutationTestCtx(t, cache, func(_ context.Context, proc string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			if proc != "qm.listTasks" {
				t.Errorf("unexpected proc %q", proc)
			}
			n := calls.Add(1)
			started <- struct{}{}
			if n == 1 {
				<-release
			}
			filter := in.(string)
			if n == 1 {
				*(outPtr.(*[]string)) = []string{filter + ":one"}
			} else {
				*(outPtr.(*[]string)) = []string{filter + ":one", filter + ":two"}
			}
			return nil
		})

		q := UseQueryStatic(ctx, listTasks, "open", WithQueryTags("tasks"))

		// Wait for initial fetch to enter transport.
		<-started
		if !q.IsLoading(rx.Untracked()) {
			t.Fatal("expected Loading=true during initial fetch")
		}
		if q.IsReady(rx.Untracked()) {
			t.Fatal("expected Ready=false before initial fetch completes")
		}
		if _, ok := q.Data(rx.Untracked()); ok {
			t.Fatal("expected Data ok=false before initial fetch completes")
		}

		// Release initial fetch.
		close(release)
		waitForCondition(t, "initial query ready", func() bool {
			return q.IsReady(rx.Untracked()) && !q.IsLoading(rx.Untracked())
		})

		got, ok := q.Data(rx.Untracked())
		if !ok || !slices.Equal(got, []string{"open:one"}) {
			t.Fatalf("Data = (%v, %v), want ([open:one], true)", got, ok)
		}
		if val := q.Value(rx.Untracked()); !slices.Equal(val, []string{"open:one"}) {
			t.Fatalf("Value = %v, want [open:one]", val)
		}
		if err := q.Err(rx.Untracked()); err != nil {
			t.Fatalf("unexpected Err: %v", err)
		}

		// Refetch forces refresh even though WithStaleTime is 1 minute.
		q.Refetch()
		<-started
		waitForCondition(t, "refetched query updated", func() bool {
			v, ok := q.Data(rx.Untracked())
			return ok && !q.IsLoading(rx.Untracked()) && len(v) == 2
		})
		got, ok = q.Data(rx.Untracked())
		if !ok || !slices.Equal(got, []string{"open:one", "open:two"}) {
			t.Fatalf("after Refetch Data = (%v, %v), want ([open:one open:two], true)", got, ok)
		}
		if calls.Load() != 2 {
			t.Fatalf("calls = %d, want 2", calls.Load())
		}
	})
}

func TestUseQueryInitialDataAndKeepPreviousData(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRegistry()
		getCount := Query[string, int](reg, "qm.getCount")

		filterSig := rx.New("a")
		release := make(chan struct{})
		started := make(chan struct{}, 2)

		cache := NewQueryCache()
		ctx, _ := newQueryMutationTestCtx(t, cache, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			started <- struct{}{}
			<-release
			if in.(string) == "a" {
				*(outPtr.(*int)) = 10
			} else {
				*(outPtr.(*int)) = 20
			}
			return nil
		})

		q := UseQuery(ctx, getCount, filterSig.Get,
			WithInitialData(1),
			WithKeepPreviousData(true),
		)
		if !q.IsReady(rx.Untracked()) || q.Value(rx.Untracked()) != 1 {
			t.Fatalf("expected seeded initial data 1, got ready=%v val=%d", q.IsReady(rx.Untracked()), q.Value(rx.Untracked()))
		}

		filterSig.Set("b")
		<-started
		if !q.IsLoading(rx.Untracked()) {
			t.Fatal("expected Loading=true while refetching with keepPreviousData")
		}
		if v, ok := q.Data(rx.Untracked()); !ok || v != 1 {
			t.Fatalf("expected previous data (1, true) while loading, got (%d, %v)", v, ok)
		}

		close(release)
		waitForCondition(t, "new value 20 ready", func() bool {
			v, ok := q.Data(rx.Untracked())
			return ok && !q.IsLoading(rx.Untracked()) && v == 20
		})
	})
}

func TestUseMutationInvalidatesTaggedQueries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRegistry()
		listTasks := Query[struct{}, []string](reg, "qm.tasks.list")
		addTask := Action[string, string](reg, "qm.tasks.add")

		var mu sync.Mutex
		tasks := []string{"buy milk"}
		var listCalls atomic.Int32
		var gotSuccessOut string

		cache := NewQueryCache()
		ctx, _ := newQueryMutationTestCtx(t, cache, func(_ context.Context, proc string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
			mu.Lock()
			defer mu.Unlock()
			switch proc {
			case "qm.tasks.list":
				listCalls.Add(1)
				*(outPtr.(*[]string)) = slices.Clone(tasks)
			case "qm.tasks.add":
				title := in.(string)
				tasks = append(tasks, title)
				*(outPtr.(*string)) = title
			}
			return nil
		})

		q := UseQueryStatic(ctx, listTasks, struct{}{}, WithQueryTags("tasks"))
		waitForCondition(t, "initial tasks loaded", func() bool {
			return q.IsReady(rx.Untracked()) && !q.IsLoading(rx.Untracked())
		})
		if v := q.Value(rx.Untracked()); !slices.Equal(v, []string{"buy milk"}) {
			t.Fatalf("initial tasks = %v, want [buy milk]", v)
		}

		client := NewClient(WithClientBuildVersion("build-42"))
		mut := UseMutation(ctx, addTask,
			WithMutationClient(client),
			WithInvalidates("tasks"),
			WithOnSuccess[string, string](func(_ string, out string) {
				gotSuccessOut = out
			}),
		)

		out, err := mut.RunSync(ctx, "write tests")
		if err != nil {
			t.Fatalf("RunSync failed: %v", err)
		}
		if out != "write tests" || gotSuccessOut != "write tests" {
			t.Fatalf("out=%q gotSuccessOut=%q", out, gotSuccessOut)
		}
		if d, ok := mut.Data(rx.Untracked()); !ok || d != "write tests" {
			t.Fatalf("mut.Data = (%q, %v), want (write tests, true)", d, ok)
		}
		if mut.IsPending(rx.Untracked()) {
			t.Fatal("expected mut.Pending=false after completion")
		}
		if mut.Err(rx.Untracked()) != nil {
			t.Fatalf("unexpected mut.Err: %v", mut.Err(rx.Untracked()))
		}

		// Mutation invalidation must automatically refetch the tagged UseQuery.
		waitForCondition(t, "tagged query refetched after mutation", func() bool {
			v, ok := q.Data(rx.Untracked())
			return ok && !q.IsLoading(rx.Untracked()) && slices.Equal(v, []string{"buy milk", "write tests"})
		})
		if listCalls.Load() < 2 {
			t.Fatalf("expected at least 2 list calls, got %d", listCalls.Load())
		}
	})
}

func TestUseMutationOptimisticRollbackOnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRegistry()
		listTasks := Query[struct{}, []string](reg, "qm.opt.list")
		addTask := Action[string, string](reg, "qm.opt.add")

		boom := errors.New("server failed")
		started := make(chan struct{})
		release := make(chan struct{})
		var errSeen error
		var sawOptimisticDuringRPC atomic.Bool

		cache := NewQueryCache()
		var q *QueryHandle[[]string]
		ctx, _ := newQueryMutationTestCtx(t, cache, func(_ context.Context, proc string, _ ProcedureKind, _ Codec, _ any, outPtr any) error {
			switch proc {
			case "qm.opt.list":
				*(outPtr.(*[]string)) = []string{"existing"}
				return nil
			case "qm.opt.add":
				// Optimistic update MUST already be visible before the RPC finishes.
				if v, ok := q.Data(rx.Untracked()); ok && slices.Equal(v, []string{"existing", "temp"}) {
					sawOptimisticDuringRPC.Store(true)
				}
				close(started)
				<-release
				return boom
			}
			return nil
		})

		q = UseQueryStatic(ctx, listTasks, struct{}{}, WithQueryTags("tasks"))
		waitForCondition(t, "initial list ready", func() bool {
			return q.IsReady(rx.Untracked()) && !q.IsLoading(rx.Untracked())
		})

		errCh := make(chan error, 1)
		mut := UseMutation(ctx, addTask,
			WithInvalidates("tasks"),
			WithOptimistic[string, string](func(title string) func() {
				return q.SetOptimistic(func(cur []string) []string {
					return append(slices.Clone(cur), title)
				})
			}),
			WithMutationOnError[string, string](func(_ string, err error) {
				errCh <- err
			}),
		)

		mut.Run("temp")
		<-started
		if !mut.IsPending(rx.Untracked()) {
			t.Fatal("expected mut.Pending=true while RPC is in flight")
		}
		if !sawOptimisticDuringRPC.Load() {
			t.Fatal("expected optimistic state to be visible immediately before RPC completed")
		}

		close(release)
		waitForCondition(t, "mutation finished with error", func() bool {
			return !mut.IsPending(rx.Untracked()) && mut.Err(rx.Untracked()) != nil
		})
		select {
		case errSeen = <-errCh:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for WithMutationOnError callback")
		}
		if !errors.Is(mut.Err(rx.Untracked()), boom) || !errors.Is(errSeen, boom) {
			t.Fatalf("mut.Err=%v errSeen=%v, want %v", mut.Err(rx.Untracked()), errSeen, boom)
		}
		// Rollback must restore exact previous state.
		got, ok := q.Data(rx.Untracked())
		if !ok || !slices.Equal(got, []string{"existing"}) {
			t.Fatalf("after rollback Data = (%v, %v), want ([existing], true)", got, ok)
		}
	})
}

func TestUseQuerySetOptimisticIdempotentAndNestedRollback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRegistry()
		listTasks := Query[struct{}, []string](reg, "qm.nested.list")

		cache := NewQueryCache()
		ctx, _ := newQueryMutationTestCtx(t, cache, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, _ any, outPtr any) error {
			*(outPtr.(*[]string)) = []string{"a"}
			return nil
		})

		q := UseQueryStatic(ctx, listTasks, struct{}{})
		waitForCondition(t, "initial ready", func() bool {
			return q.IsReady(rx.Untracked())
		})

		r1 := q.SetOptimistic(func(cur []string) []string { return append(slices.Clone(cur), "b") })
		r2 := q.SetOptimistic(func(cur []string) []string { return append(slices.Clone(cur), "c") })

		if got := q.Value(rx.Untracked()); !slices.Equal(got, []string{"a", "b", "c"}) {
			t.Fatalf("after 2 optimistic updates = %v, want [a b c]", got)
		}

		r1()
		r1() // idempotent
		if got := q.Value(rx.Untracked()); !slices.Equal(got, []string{"a", "c"}) {
			t.Fatalf("after non-top rollback = %v, want [a c] (b removed, c rebased)", got)
		}

		r2()
		r2() // idempotent
		if got := q.Value(rx.Untracked()); !slices.Equal(got, []string{"a"}) {
			t.Fatalf("after all rollbacks = %v, want [a]", got)
		}
	})
}

func TestUseQueryOwnerDisposeCleansUpTagListeners(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRegistry()
		listTasks := Query[struct{}, []string](reg, "qm.dispose.list")

		var calls atomic.Int32
		cache := NewQueryCache()
		rootCtx, rootOwner := rx.NewRootContext(context.Background())
		t.Cleanup(rootOwner.Dispose)
		childOwner := rootOwner.NewChild()
		ctx := rx.WithOwner(rootCtx, childOwner)
		ctx = ProvideQueryCache(ctx, cache)
		ctx = WithTransport(ctx, func(_ context.Context, _ string, _ ProcedureKind, _ Codec, _ any, outPtr any) error {
			calls.Add(1)
			*(outPtr.(*[]string)) = []string{"item"}
			return nil
		})

		q := UseQueryStatic(ctx, listTasks, struct{}{}, WithQueryTags("tasks"))
		waitForCondition(t, "query ready before dispose", func() bool {
			return q.IsReady(rx.Untracked())
		})

		cache.mu.Lock()
		beforeCount := len(cache.listeners[listTasks.Name()])
		cache.mu.Unlock()
		if beforeCount != 1 {
			t.Fatalf("expected 1 listener before dispose, got %d", beforeCount)
		}

		childOwner.Dispose()

		cache.mu.Lock()
		afterCount := len(cache.listeners[listTasks.Name()])
		cache.mu.Unlock()
		if afterCount != 0 {
			t.Fatalf("expected 0 listeners after Owner.Dispose, got %d", afterCount)
		}

		prevCalls := calls.Load()
		cache.InvalidateTag("tasks")
		time.Sleep(25 * time.Millisecond)
		if calls.Load() != prevCalls {
			t.Fatalf("expected no refetch after dispose, calls went from %d to %d", prevCalls, calls.Load())
		}
	})
}

func TestProvideQueryCacheSharedAndPreservedOnChildDispose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := NewQueryCache()
		ctx := ProvideQueryCache(nil, cache)
		got, ok := QueryCacheFromContext(ctx)
		if !ok || got != cache {
			t.Fatalf("QueryCacheFromContext = (%v, %v), want (%v, true)", got, ok, cache)
		}

		// Nil cache leaves ctx unchanged.
		unchanged := ProvideQueryCache(ctx, nil)
		got, ok = QueryCacheFromContext(unchanged)
		if !ok || got != cache {
			t.Fatalf("ProvideQueryCache(ctx, nil) shadowed existing cache: (%v, %v)", got, ok)
		}

		// Child owner disposal must NOT wipe caller-owned shared cache.
		rootCtx, rootOwner := rx.NewRootContext(context.Background())
		defer rootOwner.Dispose()
		child := rootOwner.NewChild()
		childCtx := ProvideQueryCache(rx.WithOwner(rootCtx, child), cache)
		cache.RegisterTags("shared.proc", "shared")
		_ = childCtx
		child.Dispose()

		cache.mu.Lock()
		_, exists := cache.tagProcs["shared"]
		cache.mu.Unlock()
		if !exists {
			t.Fatal("expected caller-provided QueryCache to remain intact after child Owner.Dispose")
		}
	})
}
