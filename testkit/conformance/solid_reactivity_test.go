//go:build !js || !wasm

package conformance_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// conformanceGuardCompiledOut reports whether the dev-only guard that reports
// code is compiled out under -tags production (the blocked-sink guards drop
// instead of panicking there; duplicate keys dedupe; memo writes are unchecked).
func conformanceGuardCompiledOut(code errcode.Code) bool {
	switch code {
	case errcode.SecUnsafeAttr, errcode.RXDupKey, errcode.RXMemoWrite:
		return true
	}
	return false
}

func assertPanicsErrCode(t *testing.T, want errcode.Code, fn func()) {
	t.Helper()
	if conformanceProductionBuild && conformanceGuardCompiledOut(want) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panic %v in production build, want the %s guard compiled out", r, want)
			}
		}()
		fn()
		return
	}
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected panic with code %s, got nil", want)
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("expected error panic, got %T (%v)", r, r)
		}
		got, ok := errcode.CodeOf(err)
		if !ok || got != want {
			t.Fatalf("panic code = %q (ok=%v), want %q (err=%v)", got, ok, want, err)
		}
	}()
	fn()
}

type caseInsensitiveUser struct {
	ID   int
	Name string
}

type stringCodec struct{}

func (stringCodec) Marshal(v any) ([]byte, error) {
	return []byte(v.(string)), nil
}

func (stringCodec) Unmarshal(data []byte, dst any) error {
	*(dst.(*string)) = string(data)
	return nil
}

// Adapted from SolidJS signals.spec.ts: get/set/update/peek, equality cutoff,
// custom WithEqual, untracked reads, multiple subscribers, and batch self-updates.
func TestSolidSignalsConformance(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	// 1. Get / Set / Update / Peek + Const
	c := rx.Const("static")
	if c(rx.Untracked()) != "static" || c(rx.Untracked()) != "static" {
		t.Fatalf("Const got (%q, %q), want static", c(rx.Untracked()), c(rx.Untracked()))
	}

	count := rx.New(1)
	if count.Peek() != 1 || count.Get(rx.Untracked()) != 1 {
		t.Fatalf("initial signal got %d, want 1", count.Peek())
	}

	var observed []int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, count.Get(tr))
	})
	if len(observed) != 1 || observed[0] != 1 {
		t.Fatalf("initial watch observed %v, want [1]", observed)
	}

	// Equality cutoff: setting same value is a no-op.
	count.Set(1)
	if len(observed) != 1 {
		t.Fatalf("equal Set notified subscriber: %v", observed)
	}

	count.Set(2)
	count.Update(func(cur int) int { return cur * 5 })
	if count.Peek() != 10 {
		t.Fatalf("after Update Peek = %d, want 10", count.Peek())
	}
	if len(observed) != 3 || observed[1] != 2 || observed[2] != 10 {
		t.Fatalf("observed = %v, want [1 2 10]", observed)
	}

	// 2. Custom equality via rx.NewEqual
	eqSig := rx.NewEqual(caseInsensitiveUser{ID: 1, Name: "Ada"}, func(a, b caseInsensitiveUser) bool {
		return a.ID == b.ID && strings.EqualFold(a.Name, b.Name)
	})
	eqRuns := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = eqSig.Get(tr)
		eqRuns++
	})
	eqSig.Set(caseInsensitiveUser{ID: 1, Name: "ADA"})
	if eqRuns != 1 {
		t.Fatalf("custom WithEqual triggered re-run on equivalent value: eqRuns=%d", eqRuns)
	}
	eqSig.Set(caseInsensitiveUser{ID: 1, Name: "Grace"})
	if eqRuns != 2 {
		t.Fatalf("custom WithEqual failed to trigger on distinct value: eqRuns=%d", eqRuns)
	}

	// 3. Untracked reads inside a reactive scope
	trackedSig := rx.New(1)
	untrackedSig := rx.New(100)
	untrackRuns := 0
	var untrackSum int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		untrackRuns++
		untrackSum = trackedSig.Get(tr) + untrackedSig.Get(rx.Untracked())
	})
	untrackedSig.Set(200) // must NOT re-run
	if untrackRuns != 1 || untrackSum != 101 {
		t.Fatalf("untracked write triggered re-run: runs=%d sum=%d", untrackRuns, untrackSum)
	}
	trackedSig.Set(2) // picks up latest untrackedSig=200
	if untrackRuns != 2 || untrackSum != 202 {
		t.Fatalf("tracked write got runs=%d sum=%d, want (2, 202)", untrackRuns, untrackSum)
	}

	// 4. Multiple subscribers & batch self-update
	bSig := rx.New(0)
	var subLog []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		subLog = append(subLog, "s1:"+string(rune('0'+bSig.Get(tr))))
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		subLog = append(subLog, "s2:"+string(rune('0'+bSig.Get(tr))))
	})
	subLog = nil
	rx.Batch(ctx, func() {
		bSig.Update(func(v int) int { return v + 1 })
		bSig.Update(func(v int) int { return v + 2 })
		bSig.Update(func(v int) int { return v + 3 })
	})
	if bSig.Peek() != 6 {
		t.Fatalf("batch self-updates Peek = %d, want 6", bSig.Peek())
	}
	if len(subLog) != 2 || subLog[0] != "s1:6" || subLog[1] != "s2:6" {
		t.Fatalf("batch multi-subscriber log = %v, want [s1:6 s2:6]", subLog)
	}
}

// Adapted from SolidJS memo.spec.ts: diamond glitch-freedom, multi-level chains,
// lazy pull evaluation, early cutoff, dynamic conditional dependency switching,
// cycle detection (FW-RX-CYCLE), and memo write-guard (FW-RX-MEMO-WRITE).
func TestSolidMemosConformance(t *testing.T) {
	t.Parallel()

	t.Run("DiamondGlitchFreedomAndMultiLevelChain", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		a := rx.New(1)
		b := rx.NewMemo(ctx, func(tr *rx.Track) int { return a.Get(tr) * 2 })
		c := rx.NewMemo(ctx, func(tr *rx.Track) int { return a.Get(tr) * 3 })

		var dEvals int
		d := rx.NewMemo(ctx, func(tr *rx.Track) int {
			dEvals++
			return b.Get(tr) + c.Get(tr)
		})

		// Multi-level diamond: D -> E, F -> G
		e := rx.NewMemo(ctx, func(tr *rx.Track) int { return d.Get(tr) + 1 })
		f := rx.NewMemo(ctx, func(tr *rx.Track) int { return d.Get(tr) * 10 })
		var gHistory []int
		g := rx.NewMemo(ctx, func(tr *rx.Track) int {
			val := e.Get(tr) + f.Get(tr)
			gHistory = append(gHistory, val)
			return val
		})

		var watchLog []int
		rx.WatchSync(ctx, func(tr *rx.Track) {
			watchLog = append(watchLog, g.Get(tr))
		})

		if dEvals != 1 || watchLog[0] != 56 {
			t.Fatalf("initial diamond got dEvals=%d watchLog=%v, want (1, [56])", dEvals, watchLog)
		}

		// Mutate A: D evaluates ONCE, G evaluates ONCE, Watch sees NO intermediate glitch!
		a.Set(2)
		if dEvals != 2 {
			t.Fatalf("diamond evaluated D %d times across 1 change, want 2 total", dEvals)
		}
		if len(gHistory) != 2 || gHistory[1] != 111 {
			t.Fatalf("multi-level diamond gHistory = %v, want [56 111]", gHistory)
		}
		if len(watchLog) != 2 || watchLog[1] != 111 {
			t.Fatalf("watchLog = %v, want [56 111]", watchLog)
		}
	})

	t.Run("LazyPullAndEarlyCutoff", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		src := rx.New(2)
		lazyRuns := 0
		lazyMemo := rx.NewMemo(ctx, func(tr *rx.Track) int {
			lazyRuns++
			return src.Get(tr) * 10
		})
		if lazyRuns != 0 {
			t.Fatalf("memo evaluated eagerly before first Get: lazyRuns=%d", lazyRuns)
		}
		if got := lazyMemo.Get(rx.Untracked()); got != 20 || lazyRuns != 1 {
			t.Fatalf("first pull got (%d, runs=%d), want (20, 1)", got, lazyRuns)
		}
		// Multiple signal writes without pulling must not evaluate lazyMemo.
		src.Set(3)
		src.Set(4)
		src.Set(5)
		if lazyRuns != 1 {
			t.Fatalf("unobserved memo evaluated on writes: lazyRuns=%d", lazyRuns)
		}
		if got := lazyMemo.Get(rx.Untracked()); got != 50 || lazyRuns != 2 {
			t.Fatalf("second pull got (%d, runs=%d), want (50, 2)", got, lazyRuns)
		}

		// Early cutoff: isEven memo stays true for 2 -> 4 -> 6, so downstream watch does NOT re-run.
		num := rx.New(2)
		isEven := rx.NewMemo(ctx, func(tr *rx.Track) bool {
			return num.Get(tr)%2 == 0
		})
		downstreamRuns := 0
		var lastEven bool
		rx.WatchSync(ctx, func(tr *rx.Track) {
			downstreamRuns++
			lastEven = isEven.Get(tr)
		})
		if downstreamRuns != 1 || !lastEven {
			t.Fatalf("initial downstream got (%d, %v)", downstreamRuns, lastEven)
		}
		num.Set(4)
		num.Set(6)
		if downstreamRuns != 1 {
			t.Fatalf("early cutoff failed: downstream re-ran %d times", downstreamRuns)
		}
		num.Set(7)
		if downstreamRuns != 2 || lastEven {
			t.Fatalf("expected downstream re-run on parity flip, got (%d, %v)", downstreamRuns, lastEven)
		}
	})

	t.Run("DynamicConditionalDepSwitching", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		useA := rx.New(true)
		a := rx.New("A1")
		b := rx.New("B1")

		evals := 0
		selected := rx.NewMemo(ctx, func(tr *rx.Track) string {
			evals++
			if useA.Get(tr) {
				return a.Get(tr)
			}
			return b.Get(tr)
		})

		var out string
		rx.WatchSync(ctx, func(tr *rx.Track) {
			out = selected.Get(tr)
		})
		if out != "A1" || evals != 1 {
			t.Fatalf("initial got (%q, %d)", out, evals)
		}

		// Inactive branch B must not trigger recomputation.
		b.Set("B2")
		if evals != 1 || out != "A1" {
			t.Fatalf("inactive branch B triggered recompute: evals=%d out=%q", evals, out)
		}

		// Switch to branch B.
		useA.Set(false)
		if evals != 2 || out != "B2" {
			t.Fatalf("branch switch got (%q, %d), want (B2, 2)", out, evals)
		}

		// Formerly active branch A is now unsubscribed cleanly.
		a.Set("A2")
		a.Set("A3")
		if evals != 2 || out != "B2" {
			t.Fatalf("unsubscribed branch A triggered recompute: evals=%d out=%q", evals, out)
		}
	})

	t.Run("CycleDetectionAndMemoWriteGuard", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		// Memo write-guard: FW-RX-MEMO-WRITE
		target := rx.New(0)
		illegal := rx.NewMemo(ctx, func(_ *rx.Track) int {
			target.Set(42)
			return 1
		})
		assertPanicsErrCode(t, errcode.RXMemoWrite, func() {
			_ = illegal.Get(rx.Untracked())
		})

		// Cycle detection: FW-RX-CYCLE
		cyc := rx.New(0)
		assertPanicsErrCode(t, errcode.RXCycle, func() {
			rx.WatchSync(ctx, func(tr *rx.Track) {
				v := cyc.Get(tr)
				cyc.Set(v + 1)
			})
		})
	})
}

// Adapted from SolidJS effect.spec.ts & owner.spec.ts: deferred mount execution,
// LIFO cleanups, cascading nested owner disposal, batch coalescing, and Provide/Use DI.
func TestSolidEffectsOwnersAndDIConformance(t *testing.T) {
	t.Parallel()

	t.Run("DeferredMountEffectsAndLIFOCleanups", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		rt := root.Runtime()

		sig := rx.New(1)
		var timeline []string

		rxinternal.BeginMount(rt)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			timeline = append(timeline, "watch:"+string(rune('0'+sig.Get(tr))))
		})
		rx.Effect(ctx, func(effCtx context.Context, tr *rx.Track) {
			v := sig.Get(tr)
			timeline = append(timeline, "effect:"+string(rune('0'+v)))
			tr.OnCleanup(func() {
				timeline = append(timeline, "track-cleanup:"+string(rune('0'+v)))
			})
			rx.OnCleanup(effCtx, func() {
				timeline = append(timeline, "effctx-cleanup:"+string(rune('0'+v)))
			})
		})

		// During BeginMount..EndMount, Watch ran synchronously, Effect is deferred.
		if len(timeline) != 1 || timeline[0] != "watch:1" {
			t.Fatalf("during mount timeline = %v, want [watch:1]", timeline)
		}

		rxinternal.EndMount(rt)
		if len(timeline) != 2 || timeline[1] != "effect:1" {
			t.Fatalf("after EndMount timeline = %v, want [watch:1 effect:1]", timeline)
		}

		// Re-run disposes prior Effect run cleanups before executing run 2.
		sig.Set(2)
		wantAfterSet := []string{
			"watch:1", "effect:1",
			"watch:2", "track-cleanup:1", "effctx-cleanup:1", "effect:2",
		}
		if strings.Join(timeline, ",") != strings.Join(wantAfterSet, ",") {
			t.Fatalf("after Set(2) timeline = %v, want %v", timeline, wantAfterSet)
		}

		// Disposal runs cleanups in LIFO order.
		root.Dispose()
		if len(timeline) < 2 {
			t.Fatalf("disposal cleanups missing: %v", timeline)
		}
		lastTwo := timeline[len(timeline)-2:]
		if lastTwo[0] != "effctx-cleanup:2" || lastTwo[1] != "track-cleanup:2" {
			t.Fatalf("disposal cleanups not in LIFO order: got lastTwo=%v full=%v", lastTwo, timeline)
		}
	})

	t.Run("NestedOwnerDisposalAndBatchCoalescing", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		mid := root.NewChild()
		leaf := mid.NewChild()
		leafCtx := rx.WithOwner(ctx, leaf)

		var order []string
		root.OnCleanup(func() { order = append(order, "root") })
		mid.OnCleanup(func() { order = append(order, "mid-1") })
		mid.OnCleanup(func() { order = append(order, "mid-2") })
		leaf.OnCleanup(func() { order = append(order, "leaf") })

		// Nested batches flush once at outermost exit.
		a := rx.New(0)
		b := rx.New(0)
		flushes := 0
		rx.WatchSync(leafCtx, func(tr *rx.Track) {
			_ = a.Get(tr) + b.Get(tr)
			flushes++
		})
		rx.Batch(leafCtx, func() {
			a.Set(1)
			rx.Batch(leafCtx, func() {
				b.Set(2)
				if flushes != 1 {
					t.Fatalf("flushed inside inner batch: flushes=%d", flushes)
				}
			})
			if flushes != 1 {
				t.Fatalf("flushed before outer batch ended: flushes=%d", flushes)
			}
		})
		if flushes != 2 {
			t.Fatalf("expected 1 coalesced flush at outermost exit, got flushes=%d", flushes)
		}

		// Cascading disposal: root -> mid -> leaf
		root.Dispose()
		if !root.Disposed() || !mid.Disposed() || !leaf.Disposed() {
			t.Fatal("expected cascading disposal of all descendants")
		}
		select {
		case <-leafCtx.Done():
		default:
			t.Fatal("expected leafCtx.Done() to be closed")
		}
		want := "leaf,mid-2,mid-1,root"
		if got := strings.Join(order, ","); got != want {
			t.Fatalf("cascading LIFO cleanup order = %q, want %q", got, want)
		}
	})

	t.Run("ScopedContextDIShadowingAndFallback", func(t *testing.T) {
		themeKey := rx.NewKey[string]()
		missingKey := rx.NewKey[int]()

		rootCtx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		if _, ok := rx.Use(rootCtx, themeKey); ok {
			t.Fatal("expected empty context lookup to return ok=false")
		}
		assertPanicsErrCode(t, errcode.RXNoOwner, func() {
			_ = rx.MustUse(rootCtx, missingKey)
		})

		providedRoot := rx.Provide(rootCtx, themeKey, "light")
		shadowedChild := rx.Provide(providedRoot, themeKey, "dark")
		siblingCtx := rx.WithOwner(providedRoot, root.NewChild())

		if got := rx.MustUse(providedRoot, themeKey); got != "light" {
			t.Fatalf("root theme = %q, want light", got)
		}
		if got := rx.MustUse(shadowedChild, themeKey); got != "dark" {
			t.Fatalf("shadowed child theme = %q, want dark", got)
		}
		if got := rx.MustUse(siblingCtx, themeKey); got != "light" {
			t.Fatalf("sibling fallback theme = %q, want light", got)
		}
	})
}

// Adapted from SolidJS selector.spec.ts: O(1) fanout on 1,000 keys and cleanup on disposal.
func TestSolidSelectorConformance(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	activeID := rx.New(0)
	sel := rx.NewSelector(ctx, activeID.Get)

	const numKeys = 1000
	runs := make([]int, numKeys)
	owners := make([]*rx.Owner, numKeys)

	for i := 0; i < numKeys; i++ {
		key := i + 1
		idx := i
		owners[i] = root.NewChild()
		rxinternal.WatchWithOwner(owners[i], func(tr *rx.Track) {
			runs[idx]++
			_ = sel.IsSelected(tr, key)
		})
	}

	// Select key 10 -> only key 10 watcher runs.
	activeID.Set(10)
	extra := 0
	for i := 0; i < numKeys; i++ {
		extra += runs[i] - 1
	}
	if extra != 1 || runs[9] != 2 || !sel.PeekSelected(10) {
		t.Fatalf("first select extra=%d runs[9]=%d peek=%v", extra, runs[9], sel.PeekSelected(10))
	}

	// Setting identical key is a no-op.
	activeID.Set(10)
	if runs[9] != 2 {
		t.Fatalf("same key notified watcher again: runs[9]=%d", runs[9])
	}

	// Transition 10 -> 750 notifies ONLY 2 watchers out of 1,000!
	activeID.Set(750)
	if runs[9] != 3 || runs[749] != 2 {
		t.Fatalf("transition runs[9]=%d runs[749]=%d, want (3, 2)", runs[9], runs[749])
	}
	extra = 0
	for i := 0; i < numKeys; i++ {
		extra += runs[i] - 1
	}
	if extra != 3 {
		t.Fatalf("total extra runs = %d, want 3 (1 + 2)", extra)
	}

	// Dispose watcher for key 750, then transition 750 -> 500:
	// disposed key 750 must NOT run; only key 500 runs.
	owners[749].Dispose()
	activeID.Set(500)
	if runs[749] != 2 || runs[499] != 2 {
		t.Fatalf("after dispose runs[749]=%d runs[499]=%d, want (2, 2)", runs[749], runs[499])
	}
}

// Adapted from SolidJS resource.spec.ts: Resource lifecycle, stale cancellation,
// optimistic Mutate, SSR boot hydration, and Action concurrency modes.
func TestSolidResourceAndActionConformance(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		// 1. SSR Boot hydration skips initial fetch
		rxinternal.SetBootData(root.Runtime(), "profile", []byte("hydrated-user"))
		bootFetched := false
		bootRes := rx.NewResource(ctx, func(_ context.Context) (string, error) {
			bootFetched = true
			return "remote-user", nil
		}, rx.WithKey[string]("profile"), rx.WithCodec[string](stringCodec{}))
		if bootFetched {
			t.Fatal("boot-hydrated Resource fired initial fetch")
		}
		if v, ok := bootRes.Data(rx.Untracked()); !ok || v != "hydrated-user" {
			t.Fatalf("bootRes.Ready = (%q, %v), want (hydrated-user, true)", v, ok)
		}

		// 2. Resource: pending -> ready -> error -> refetch -> optimistic Mutate + stale cancellation
		src := rx.New(1)
		req1Cancelled := atomic.Bool{}
		releaseReq2 := make(chan struct{})
		shouldErr := atomic.Bool{}

		res := rx.NewResourceSource(ctx, src.Get, func(fctx context.Context, id int) (string, error) {
			if id == 1 {
				<-fctx.Done()
				req1Cancelled.Store(true)
				return "", fctx.Err()
			}
			if id == 2 {
				<-releaseReq2
			}
			if shouldErr.Load() {
				return "", errors.New("fetch-failed")
			}
			return "data-" + string(rune('0'+id)), nil
		}, rx.WithKeepPrevious[string]())

		synctest.Wait()
		if res.State(rx.Untracked()) != rx.ResourcePending {
			t.Fatalf("state = %v, want ResourcePending", res.State(rx.Untracked()))
		}

		// Switch source 1 -> 2 while request 1 is still in flight; stale request 1 is cancelled!
		src.Set(2)
		synctest.Wait()
		if !req1Cancelled.Load() {
			t.Fatal("stale request 1 was not cancelled on source change")
		}

		close(releaseReq2)
		synctest.Wait()
		if v, ok := res.Data(rx.Untracked()); !ok || v != "data-2" {
			t.Fatalf("ready after req2 = (%q, %v), want (data-2, true)", v, ok)
		}

		// Refetch with error preserves error state
		shouldErr.Store(true)
		res.Refetch()
		synctest.Wait()
		if res.State(rx.Untracked()) != rx.ResourceErrored || res.Err(rx.Untracked()) == nil {
			t.Fatalf("expected ResourceErrored, got state=%v err=%v", res.State(rx.Untracked()), res.Err(rx.Untracked()))
		}

		// Refetch recovery + optimistic Mutate
		shouldErr.Store(false)
		res.Refetch()
		synctest.Wait()
		if v := res.Get(rx.Untracked()); v != "data-2" {
			t.Fatalf("refetch recovered got %q, want data-2", v)
		}
		res.Mutate("optimistic")
		if v, ok := res.Data(rx.Untracked()); !ok || v != "optimistic" {
			t.Fatalf("Mutate got (%q, %v), want (optimistic, true)", v, ok)
		}

		// 3. Action concurrency modes: ActionDrop vs ActionLatest vs ActionQueue
		dropGate := make(chan struct{})
		var dropMu sync.Mutex
		var dropRaw []int
		dropAct := rx.NewAction(ctx, func(_ context.Context, v int) (int, error) {
			dropMu.Lock()
			dropRaw = append(dropRaw, v)
			dropMu.Unlock()
			<-dropGate
			return v * 10, nil
		}, rx.WithConcurrency(rx.ActionDrop))
		dropAct.Submit(1)
		synctest.Wait()
		dropAct.Submit(2) // dropped while 1 is pending
		close(dropGate)
		synctest.Wait()
		dropMu.Lock()
		dropCalls := append([]int(nil), dropRaw...)
		dropMu.Unlock()
		if len(dropCalls) != 1 || dropCalls[0] != 1 {
			t.Fatalf("ActionDrop calls = %v, want [1]", dropCalls)
		}
		if v, ok := dropAct.Data(rx.Untracked()); !ok || v != 10 {
			t.Fatalf("ActionDrop value = (%d, %v), want (10, true)", v, ok)
		}

		latestCancelled := atomic.Bool{}
		latestGate2 := make(chan struct{})
		latestAct := rx.NewAction(ctx, func(actCtx context.Context, v int) (int, error) {
			if v == 1 {
				<-actCtx.Done()
				latestCancelled.Store(true)
				return 0, actCtx.Err()
			}
			<-latestGate2
			return v * 100, nil
		}, rx.WithConcurrency(rx.ActionLatest))
		latestAct.Submit(1)
		synctest.Wait()
		latestAct.Submit(2)
		synctest.Wait()
		if !latestCancelled.Load() {
			t.Fatal("ActionLatest did not cancel prior execution")
		}
		close(latestGate2)
		synctest.Wait()
		if v, ok := latestAct.Data(rx.Untracked()); !ok || v != 200 {
			t.Fatalf("ActionLatest value = (%d, %v), want (200, true)", v, ok)
		}

		var queueMu sync.Mutex
		var queueRaw []int
		qGate := make(chan struct{})
		qAct := rx.NewAction(ctx, func(_ context.Context, v int) (int, error) {
			if v == 1 {
				<-qGate
			}
			queueMu.Lock()
			queueRaw = append(queueRaw, v)
			queueMu.Unlock()
			return v, nil
		}, rx.WithConcurrency(rx.ActionQueue))
		qAct.Submit(1)
		synctest.Wait()
		qAct.Submit(2)
		qAct.Submit(3)
		close(qGate)
		synctest.Wait()
		queueMu.Lock()
		queueOrder := append([]int(nil), queueRaw...)
		queueMu.Unlock()
		if len(queueOrder) != 3 || queueOrder[0] != 1 || queueOrder[1] != 2 || queueOrder[2] != 3 {
			t.Fatalf("ActionQueue order = %v, want [1 2 3]", queueOrder)
		}
	})
}
