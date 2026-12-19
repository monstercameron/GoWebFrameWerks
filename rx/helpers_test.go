package rx_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestBoolCombinators(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	a := rx.New(false)
	b := rx.New(true)

	notA := rx.Not(a.Get)
	if !notA(rx.Untracked()) {
		t.Fatalf("Not(false) = false, want true")
	}
	if !rx.Not(nil)(rx.Untracked()) {
		t.Fatalf("Not(nil) = false, want true")
	}

	if !rx.And()(rx.Untracked()) {
		t.Fatalf("And() = false, want true")
	}
	if rx.Or()(rx.Untracked()) {
		t.Fatalf("Or() = true, want false")
	}
	if rx.And(b.Get, nil)(rx.Untracked()) {
		t.Fatalf("And(true, nil) = true, want false")
	}
	if !rx.Or(nil, b.Get)(rx.Untracked()) {
		t.Fatalf("Or(nil, true) = false, want true")
	}

	// Verify short-circuit behavior.
	var bReads int
	countedB := func(tr *rx.Track) bool {
		bReads++
		return b.Get(tr)
	}
	andG := rx.And(a.Get, countedB)
	orG := rx.Or(rx.Not(a.Get), countedB)

	if andG(rx.Untracked()) {
		t.Fatalf("And(false, true) = true, want false")
	}
	if bReads != 0 {
		t.Fatalf("And did not short-circuit: bReads = %d, want 0", bReads)
	}
	if !orG(rx.Untracked()) {
		t.Fatalf("Or(true, true) = false, want true")
	}
	if bReads != 0 {
		t.Fatalf("Or did not short-circuit: bReads = %d, want 0", bReads)
	}

	// Verify reactive tracking inside WatchSync.
	var andObserved []bool
	var orObserved []bool
	rx.WatchSync(ctx, func(tr *rx.Track) {
		andObserved = append(andObserved, rx.And(a.Get, b.Get)(tr))
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		orObserved = append(orObserved, rx.Or(a.Get, rx.Not(b.Get))(tr))
	})

	a.Set(true)  // And: false->true (tracks a, b), Or: false->true
	b.Set(false) // And: true->false (tracks a, b), Or: unchanged (a short-circuits Or)
	a.Set(false) // And: false (re-runs on a, unsubscribes b), Or: true (via Not(b))
	b.Set(true)  // And: skipped (b unsubscribed by short-circuit!), Or: false

	wantAnd := []bool{false, true, false, false}
	if len(andObserved) != len(wantAnd) {
		t.Fatalf("andObserved = %v, want %v", andObserved, wantAnd)
	}
	for i := range wantAnd {
		if andObserved[i] != wantAnd[i] {
			t.Fatalf("andObserved[%d] = %v, want %v", i, andObserved[i], wantAnd[i])
		}
	}
	if orObserved[len(orObserved)-1] != false {
		t.Fatalf("final orObserved = %v, want false (all=%v)", orObserved[len(orObserved)-1], orObserved)
	}
}

func TestPreviousAndPreviousEqual(t *testing.T) {
	// Safe with nil getter, nil ctx, and ownerless ctx.
	if got := rx.Previous[int](context.Background(), nil)(rx.Untracked()); got != 0 {
		t.Fatalf("Previous(nil) = %d, want 0", got)
	}
	sig := rx.New(10)
	if got := rx.Previous(context.Background(), sig.Get)(rx.Untracked()); got != 0 {
		t.Fatalf("Previous(ownerless) = %d, want 0", got)
	}
	if got := rx.Previous(nil, sig.Get)(rx.Untracked()); got != 0 {
		t.Fatalf("Previous(nil ctx) = %d, want 0", got)
	}

	ctx, owner := rx.NewRootContext(context.Background())
	prev := rx.Previous(ctx, sig.Get)

	if got := prev(rx.Untracked()); got != 0 {
		t.Fatalf("initial Previous = %d, want 0", got)
	}

	var seen []int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		seen = append(seen, prev(tr))
	})

	sig.Set(20)
	sig.Set(30)
	sig.Set(20)

	want := []int{0, 10, 20, 30}
	if len(seen) != len(want) {
		t.Fatalf("seen = %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("seen[%d] = %d, want %d", i, seen[i], want[i])
		}
	}

	// PreviousEqual with custom equality ignores unchanged derived values.
	n := rx.New(1)
	isHigh := func(tr *rx.Track) bool { return n.Get(tr) >= 10 }
	prevHigh := rx.PreviousEqual(ctx, isHigh, func(a, b bool) bool { return a == b })
	var highPrevRuns int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = prevHigh(tr)
		highPrevRuns++
	})
	n.Set(2) // still false -> PreviousEqual should NOT advance
	n.Set(3) // still false
	if highPrevRuns != 1 {
		t.Fatalf("PreviousEqual advanced on equal values: runs = %d, want 1", highPrevRuns)
	}
	n.Set(10) // false -> true; previous becomes false (same as zero value for bool, so eq(false, false) skips sig notify)
	n.Set(20) // still true -> should NOT advance
	n.Set(1)  // true -> false; previous becomes true!
	if !prevHigh(rx.Untracked()) {
		t.Fatalf("prevHigh = false, want true after transition from true to false")
	}

	// After dispose, updates stop.
	owner.Dispose()
	sig.Set(99)
	if got := prev(rx.Untracked()); got != 30 {
		t.Fatalf("Previous updated after dispose: got %d, want 30", got)
	}
}

func TestAfterCommitOrderingAndDisposal(t *testing.T) {
	t.Run("inside flush runs after afterFlush DOM commit", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		var log []string
		rxinternal.SetAfterFlush(owner.Runtime(), func() {
			log = append(log, "dom-commit")
		})
		defer rxinternal.SetAfterFlush(owner.Runtime(), nil)

		sig := rx.New(0)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			v := sig.Get(tr)
			if v == 0 {
				return
			}
			log = append(log, "watch-1")
			rx.AfterCommit(ctx, func() {
				log = append(log, "after-commit-1")
			})
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			v := sig.Get(tr)
			if v == 0 {
				return
			}
			log = append(log, "watch-2")
			rx.AfterCommit(ctx, func() {
				log = append(log, "after-commit-2")
			})
		})

		sig.Set(1)

		want := []string{"watch-1", "watch-2", "dom-commit", "after-commit-1", "after-commit-2"}
		if len(log) != len(want) {
			t.Fatalf("log = %v, want %v", log, want)
		}
		for i := range want {
			if log[i] != want[i] {
				t.Fatalf("log[%d] = %q, want %q (full=%v)", i, log[i], want[i], log)
			}
		}
	})

	t.Run("inside Batch with and without signal writes", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		var log []string
		rxinternal.SetAfterFlush(owner.Runtime(), func() {
			log = append(log, "dom-commit")
		})
		defer rxinternal.SetAfterFlush(owner.Runtime(), nil)

		rx.Batch(ctx, func() {
			rx.AfterCommit(ctx, func() {
				log = append(log, "batch-after-commit")
			})
			log = append(log, "batch-body-end")
		})

		want := []string{"batch-body-end", "dom-commit", "batch-after-commit"}
		if len(log) != len(want) {
			t.Fatalf("log = %v, want %v", log, want)
		}
		for i := range want {
			if log[i] != want[i] {
				t.Fatalf("log[%d] = %q, want %q (full=%v)", i, log[i], want[i], log)
			}
		}
	})

	t.Run("BeginMount EndMount defers even across mid-mount WatchSync flush", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()
		rt := owner.Runtime()

		var log []string
		rxinternal.SetAfterFlush(rt, func() {
			log = append(log, "dom-commit")
		})
		defer rxinternal.SetAfterFlush(rt, nil)

		sig := rx.New(0)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			if sig.Get(tr) > 0 {
				log = append(log, "mid-mount-watch")
			}
		})

		rxinternal.BeginMount(rt)
		rx.AfterCommit(ctx, func() {
			log = append(log, "after-mount-commit")
		})
		rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
			log = append(log, "effect")
		})
		// Trigger a WatchSync flush during mount: AfterCommit must STILL wait for EndMount.
		sig.Set(1)
		for _, entry := range log {
			if entry == "after-mount-commit" {
				t.Fatalf("AfterCommit ran before EndMount: log=%v", log)
			}
		}
		rxinternal.EndMount(rt)

		if len(log) == 0 || log[len(log)-1] != "after-mount-commit" {
			t.Fatalf("expected after-mount-commit last, got log=%v", log)
		}
		// Ensure effect and dom-commit both happened before after-mount-commit.
		effectIdx, commitIdx, afterIdx := -1, -1, -1
		for i, e := range log {
			if e == "effect" {
				effectIdx = i
			}
			if e == "dom-commit" {
				commitIdx = i
			}
			if e == "after-mount-commit" {
				afterIdx = i
			}
		}
		if effectIdx < 0 || commitIdx <= effectIdx || afterIdx <= commitIdx {
			t.Fatalf("unexpected ordering: log=%v", log)
		}
	})

	t.Run("idle runtime runs immediately when alive", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		ran := false
		rx.AfterCommit(ctx, func() {
			ran = true
		})
		if !ran {
			t.Fatalf("AfterCommit on idle runtime did not run")
		}
	})

	t.Run("disposal prevents execution in all phases", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		rt := owner.Runtime()

		// 1. Disposed during Batch.
		child1 := owner.NewChild()
		child1Ctx := rx.WithOwner(ctx, child1)
		var ran1 bool
		rx.Batch(ctx, func() {
			rx.AfterCommit(child1Ctx, func() { ran1 = true })
			child1.Dispose()
		})
		if ran1 {
			t.Fatalf("AfterCommit ran despite Owner.Dispose during Batch")
		}

		// 2. Disposed during BeginMount before EndMount.
		child2 := owner.NewChild()
		child2Ctx := rx.WithOwner(ctx, child2)
		var ran2 bool
		var domCommits int
		rxinternal.SetAfterFlush(rt, func() { domCommits++ })
		rxinternal.BeginMount(rt)
		rx.AfterCommit(child2Ctx, func() { ran2 = true })
		child2.Dispose()
		rxinternal.EndMount(rt)
		rxinternal.SetAfterFlush(rt, nil)
		if ran2 {
			t.Fatalf("AfterCommit ran despite Owner.Dispose during BeginMount")
		}
		if domCommits == 0 {
			t.Fatalf("underlying afterFlush hook was not preserved when AfterCommit owner disposed")
		}

		// 3. Callback 1 disposes Callback 2's owner during commit.
		child3 := owner.NewChild()
		child3Ctx := rx.WithOwner(ctx, child3)
		var ran3 bool
		rx.Batch(ctx, func() {
			rx.AfterCommit(ctx, func() { child3.Dispose() })
			rx.AfterCommit(child3Ctx, func() { ran3 = true })
		})
		if ran3 {
			t.Fatalf("AfterCommit ran for owner disposed by earlier AfterCommit callback")
		}

		// 4. SSR DeferEffects(true) + Owner.Dispose without EndMount.
		ssrCtx, ssrOwner := rx.NewRootContext(context.Background())
		rxinternal.DeferEffects(ssrOwner.Runtime(), true)
		var ranSSR bool
		rx.AfterCommit(ssrCtx, func() { ranSSR = true })
		ssrOwner.Dispose()
		if ranSSR {
			t.Fatalf("AfterCommit ran during SSR disposal")
		}

		// 5. Already disposed owner.
		owner.Dispose()
		var ranDisposed bool
		rx.AfterCommit(ctx, func() { ranDisposed = true })
		if ranDisposed {
			t.Fatalf("AfterCommit ran on already-disposed owner")
		}
	})
}

func TestTimeoutHelper(t *testing.T) {
	t.Run("fires once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			var count atomic.Int32
			done := make(chan struct{})
			rx.Timeout(ctx, 15*time.Millisecond, func() {
				count.Add(1)
				close(done)
			})

			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatalf("Timeout did not fire")
			}
			if count.Load() != 1 {
				t.Fatalf("count = %d, want 1", count.Load())
			}
		})
	})

	t.Run("cancelled by owner dispose and explicit cancel", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			var fired atomic.Int32
			cancel := rx.Timeout(ctx, 30*time.Millisecond, func() { fired.Add(1) })
			cancel()
			cancel() // idempotent

			rx.Timeout(ctx, 30*time.Millisecond, func() { fired.Add(1) })
			owner.Dispose()

			time.Sleep(60 * time.Millisecond)
			if fired.Load() != 0 {
				t.Fatalf("Timeout fired after cancel/dispose: %d", fired.Load())
			}
		})
	})
}

func TestIntervalHelper(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())

		var ticks atomic.Int32
		done := make(chan struct{})
		var once sync.Once
		rx.Interval(ctx, 10*time.Millisecond, func() {
			if ticks.Add(1) >= 3 {
				once.Do(func() { close(done) })
			}
		})

		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("Interval did not tick 3 times (got %d)", ticks.Load())
		}

		owner.Dispose()
		afterDispose := ticks.Load()
		time.Sleep(50 * time.Millisecond)
		if got := ticks.Load(); got > afterDispose+1 {
			t.Fatalf("Interval kept ticking after dispose: before=%d after=%d", afterDispose, got)
		}

		// The bubble only returns once the Interval goroutine has exited.
		synctest.Wait()
	})
}

func TestThrottlerAndThrottle(t *testing.T) {
	t.Run("leading and trailing edge", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			var count atomic.Int32
			trailingCh := make(chan struct{}, 4)
			th := rx.NewThrottler(ctx, 40*time.Millisecond, func() {
				n := count.Add(1)
				if n >= 2 {
					select {
					case trailingCh <- struct{}{}:
					default:
					}
				}
			})

			// Leading edge fires immediately.
			th.Trigger()
			if got := count.Load(); got != 1 {
				t.Fatalf("leading edge count = %d, want 1", got)
			}

			// Rapid calls during cooldown coalesce into one trailing call.
			th.Trigger()
			th.Trigger()
			th.Trigger()
			if got := count.Load(); got != 1 {
				t.Fatalf("during cooldown count = %d, want 1", got)
			}

			select {
			case <-trailingCh:
			case <-time.After(time.Second):
				t.Fatalf("trailing edge did not fire")
			}
			if got := count.Load(); got != 2 {
				t.Fatalf("after trailing edge count = %d, want 2", got)
			}

			// Wait for post-trailing cooldown to expire, then verify next call is leading again.
			// Use a generous margin for Windows 15.625ms OS timer granularity.
			time.Sleep(150 * time.Millisecond)
			if got := count.Load(); got != 2 {
				t.Fatalf("unexpected extra invocation: count = %d, want 2", got)
			}
			th.Trigger()
			if got := count.Load(); got != 3 {
				t.Fatalf("post-cooldown leading edge count = %d, want 3", got)
			}
		})
	})

	t.Run("cancel and owner dispose", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			var count atomic.Int32
			th := rx.NewThrottler(ctx, 40*time.Millisecond, func() {
				count.Add(1)
			})

			th.Trigger() // leading -> 1
			th.Trigger() // schedules trailing
			th.Cancel()  // cancels trailing and clears cooldown
			time.Sleep(100 * time.Millisecond)
			if got := count.Load(); got != 1 {
				t.Fatalf("cancelled trailing edge still fired: count = %d, want 1", got)
			}

			// Still usable after Cancel until Owner.Dispose.
			th.Trigger() // leading -> 2
			th.Trigger() // schedules trailing
			owner.Dispose()
			time.Sleep(60 * time.Millisecond)
			if got := count.Load(); got != 2 {
				t.Fatalf("trailing edge fired after Owner.Dispose: count = %d, want 2", got)
			}
			th.Trigger() // no-op after dispose
			if got := count.Load(); got != 2 {
				t.Fatalf("Trigger fired after Owner.Dispose: count = %d, want 2", got)
			}
		})
	})

	t.Run("Throttle convenience wrapper", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			var count atomic.Int32
			fn := rx.Throttle(ctx, 30*time.Millisecond, func() { count.Add(1) })
			fn()
			fn()
			if got := count.Load(); got != 1 {
				t.Fatalf("Throttle leading count = %d, want 1", got)
			}
			time.Sleep(30 * time.Millisecond)
			synctest.Wait()
			if got := count.Load(); got != 2 {
				t.Fatalf("Throttle trailing count = %d, want 2", got)
			}
		})
	})
}

func TestDebounceHelper(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		var count atomic.Int32
		done := make(chan struct{}, 4)
		// Use generous spacing relative to Windows 15.625ms timer tick granularity
		// so rapid trigger bursts deterministically coalesce into a single execution.
		trigger := rx.Debounce(ctx, 120*time.Millisecond, func() {
			count.Add(1)
			done <- struct{}{}
		})

		trigger()
		time.Sleep(15 * time.Millisecond)
		trigger()
		time.Sleep(15 * time.Millisecond)
		trigger()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("Debounce did not fire")
		}
		if got := count.Load(); got != 1 {
			t.Fatalf("Debounce count = %d, want 1", got)
		}

		// Disposal cancels pending debounce.
		trigger()
		owner.Dispose()
		time.Sleep(180 * time.Millisecond)
		if got := count.Load(); got != 1 {
			t.Fatalf("Debounce fired after Owner.Dispose: count = %d, want 1", got)
		}
	})
}

func TestAutoSaveStatusString(t *testing.T) {
	cases := []struct {
		s    rx.AutoSaveStatus
		want string
	}{
		{rx.AutoSaveIdle, "idle"},
		{rx.AutoSaveUnsaved, "unsaved"},
		{rx.AutoSaveSaving, "saving"},
		{rx.AutoSaveSaved, "saved"},
		{rx.AutoSaveError, "error"},
		{rx.AutoSaveStatus(99), "unknown"},
	}
	for _, tc := range cases {
		if got := tc.s.String(); got != tc.want {
			t.Fatalf("AutoSaveStatus(%d).String() = %q, want %q", tc.s, got, tc.want)
		}
	}
}

func TestAutoSaveLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		doc := rx.New("initial")
		var (
			mu       sync.Mutex
			saved    []string
			onSavedV string
			onSavedT time.Time
			savedCh  = make(chan string, 4)
		)
		saveStarted := make(chan struct{}, 1)
		releaseSave := make(chan struct{})

		ctrl := rx.AutoSave(ctx, doc.Get, 25*time.Millisecond, func(_ context.Context, val string) error {
			select {
			case saveStarted <- struct{}{}:
			default:
			}
			<-releaseSave
			mu.Lock()
			saved = append(saved, val)
			mu.Unlock()
			return nil
		}, rx.AutoSaveOptions[string]{
			Equal: func(a, b string) bool { return a == b },
			OnSaved: func(val string, at time.Time) {
				mu.Lock()
				onSavedV = val
				onSavedT = at
				mu.Unlock()
				savedCh <- val
			},
		})

		// Initial state must be Idle without triggering a save.
		if ctrl.Status(rx.Untracked()) != rx.AutoSaveIdle {
			t.Fatalf("initial status = %v, want idle", ctrl.Status(rx.Untracked()))
		}
		if ctrl.IsDirty(rx.Untracked()) {
			t.Fatalf("initial Dirty = true, want false")
		}

		// Edit -> Unsaved + Dirty.
		doc.Set("draft 1")
		if ctrl.Status(rx.Untracked()) != rx.AutoSaveUnsaved {
			t.Fatalf("after edit status = %v, want unsaved", ctrl.Status(rx.Untracked()))
		}
		if !ctrl.IsDirty(rx.Untracked()) {
			t.Fatalf("after edit Dirty = false, want true")
		}

		// Coalesce another edit before debounce fires.
		doc.Set("draft 2")

		// Wait for debounce to trigger save -> Saving.
		select {
		case <-saveStarted:
		case <-time.After(time.Second):
			t.Fatalf("save did not start after debounce")
		}
		if ctrl.Status(rx.Untracked()) != rx.AutoSaveSaving {
			t.Fatalf("during save status = %v, want saving", ctrl.Status(rx.Untracked()))
		}

		// Release save -> Saved.
		close(releaseSave)
		select {
		case v := <-savedCh:
			if v != "draft 2" {
				t.Fatalf("OnSaved val = %q, want %q", v, "draft 2")
			}
		case <-time.After(time.Second):
			t.Fatalf("OnSaved did not fire")
		}

		if ctrl.Status(rx.Untracked()) != rx.AutoSaveSaved {
			t.Fatalf("after save status = %v, want saved", ctrl.Status(rx.Untracked()))
		}
		if ctrl.IsDirty(rx.Untracked()) {
			t.Fatalf("after save Dirty = true, want false")
		}
		if ctrl.SavedAt(rx.Untracked()).IsZero() {
			t.Fatalf("SavedAt is zero after save")
		}
		if ctrl.Err(rx.Untracked()) != nil {
			t.Fatalf("Err = %v, want nil", ctrl.Err(rx.Untracked()))
		}
		mu.Lock()
		if len(saved) != 1 || saved[0] != "draft 2" || onSavedV != "draft 2" || onSavedT.IsZero() {
			t.Fatalf("saved=%v onSavedV=%q onSavedT=%v", saved, onSavedV, onSavedT)
		}
		mu.Unlock()
	})
}

func TestAutoSaveSkipUnchangedAndResetBaseline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		type note struct {
			ID   int
			Body string
		}
		doc := rx.NewEqual(note{ID: 1, Body: "hello"}, func(a, b note) bool { return a == b })
		var saves atomic.Int32

		ctrl := rx.AutoSave(ctx, doc.Get, 25*time.Millisecond, func(_ context.Context, _ note) error {
			saves.Add(1)
			return nil
		}, rx.AutoSaveOptions[note]{
			Equal: func(a, b note) bool { return a == b },
		})

		// Edit away and revert to baseline before debounce fires -> skipped!
		doc.Set(note{ID: 1, Body: "changed"})
		if ctrl.Status(rx.Untracked()) != rx.AutoSaveUnsaved {
			t.Fatalf("status = %v, want unsaved", ctrl.Status(rx.Untracked()))
		}
		doc.Set(note{ID: 1, Body: "hello"})
		if ctrl.Status(rx.Untracked()) != rx.AutoSaveIdle {
			t.Fatalf("status after revert = %v, want idle", ctrl.Status(rx.Untracked()))
		}
		if ctrl.IsDirty(rx.Untracked()) {
			t.Fatalf("Dirty after revert = true, want false")
		}
		time.Sleep(60 * time.Millisecond)
		if saves.Load() != 0 {
			t.Fatalf("saves = %d, want 0 after revert to baseline", saves.Load())
		}

		// Switch to a different record using ResetBaseline -> no save, status Idle.
		next := note{ID: 2, Body: "second record"}
		ctrl.ResetBaseline(next)
		doc.Set(next)
		if ctrl.Status(rx.Untracked()) != rx.AutoSaveIdle {
			t.Fatalf("status after ResetBaseline = %v, want idle", ctrl.Status(rx.Untracked()))
		}
		if ctrl.IsDirty(rx.Untracked()) {
			t.Fatalf("Dirty after ResetBaseline = true, want false")
		}
		time.Sleep(60 * time.Millisecond)
		if saves.Load() != 0 {
			t.Fatalf("saves = %d, want 0 after ResetBaseline", saves.Load())
		}
	})
}

func TestAutoSaveFlushSaveNowAndCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		doc := rx.New("v0")
		var mu sync.Mutex
		var saved []string

		ctrl := rx.AutoSave(ctx, doc.Get, 500*time.Millisecond, func(_ context.Context, v string) error {
			mu.Lock()
			saved = append(saved, v)
			mu.Unlock()
			return nil
		}, rx.AutoSaveOptions[string]{
			Equal: func(a, b string) bool { return a == b },
		})

		// Flush on clean idle state is a no-op.
		ctrl.Flush()
		mu.Lock()
		if len(saved) != 0 {
			t.Fatalf("Flush on idle saved %v, want empty", saved)
		}
		mu.Unlock()

		// Edit + Cancel prevents debounce timer from firing.
		doc.Set("v1")
		ctrl.Cancel()
		time.Sleep(40 * time.Millisecond)
		mu.Lock()
		if len(saved) != 0 {
			t.Fatalf("Cancel did not prevent save: %v", saved)
		}
		mu.Unlock()

		// Flush saves the unsaved change immediately.
		ctrl.Flush()
		if ctrl.Status(rx.Untracked()) != rx.AutoSaveSaved {
			t.Fatalf("status after Flush = %v, want saved", ctrl.Status(rx.Untracked()))
		}
		mu.Lock()
		if len(saved) != 1 || saved[0] != "v1" {
			t.Fatalf("saved after Flush = %v, want [v1]", saved)
		}
		mu.Unlock()

		// Edit with long delay + Flush saves immediately and cancels debounce.
		doc.Set("v2")
		ctrl.Flush()
		mu.Lock()
		if len(saved) != 2 || saved[1] != "v2" {
			t.Fatalf("saved after second Flush = %v, want [v1 v2]", saved)
		}
		mu.Unlock()

		// SaveNow forces save even when clean.
		ctrl.SaveNow()
		mu.Lock()
		if len(saved) != 3 || saved[2] != "v2" {
			t.Fatalf("saved after SaveNow = %v, want [v1 v2 v2]", saved)
		}
		mu.Unlock()
	})
}

func TestAutoSaveErrorAndRecovery(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	doc := rx.New("v0")
	boom := errors.New("network failure")
	var shouldFail atomic.Bool
	shouldFail.Store(true)
	var onErrCalled atomic.Int32

	ctrl := rx.AutoSave(ctx, doc.Get, 20*time.Millisecond, func(_ context.Context, _ string) error {
		if shouldFail.Load() {
			return boom
		}
		return nil
	}, rx.AutoSaveOptions[string]{
		OnError: func(err error) {
			if errors.Is(err, boom) {
				onErrCalled.Add(1)
			}
		},
	})

	doc.Set("v1")
	ctrl.Flush()

	if ctrl.Status(rx.Untracked()) != rx.AutoSaveError {
		t.Fatalf("status = %v, want error", ctrl.Status(rx.Untracked()))
	}
	if !errors.Is(ctrl.Err(rx.Untracked()), boom) {
		t.Fatalf("Err = %v, want %v", ctrl.Err(rx.Untracked()), boom)
	}
	if !ctrl.IsDirty(rx.Untracked()) {
		t.Fatalf("Dirty after error = false, want true")
	}
	if onErrCalled.Load() != 1 {
		t.Fatalf("OnError count = %d, want 1", onErrCalled.Load())
	}

	// Recover on retry.
	shouldFail.Store(false)
	ctrl.Flush()
	if ctrl.Status(rx.Untracked()) != rx.AutoSaveSaved {
		t.Fatalf("status after recovery = %v, want saved", ctrl.Status(rx.Untracked()))
	}
	if ctrl.Err(rx.Untracked()) != nil {
		t.Fatalf("Err after recovery = %v, want nil", ctrl.Err(rx.Untracked()))
	}
	if ctrl.IsDirty(rx.Untracked()) {
		t.Fatalf("Dirty after recovery = true, want false")
	}
}

func TestAutoSaveSerializesConcurrentEdits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		doc := rx.New("v0")
		var (
			inFlight    atomic.Int32
			maxInFlight atomic.Int32
			mu          sync.Mutex
			saved       []string
		)
		firstStarted := make(chan struct{})
		releaseFirst := make(chan struct{})
		allDone := make(chan struct{})

		ctrl := rx.AutoSave(ctx, doc.Get, 15*time.Millisecond, func(_ context.Context, val string) error {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)

			if val == "v1" {
				close(firstStarted)
				<-releaseFirst
			}
			mu.Lock()
			saved = append(saved, val)
			n := len(saved)
			mu.Unlock()
			if n == 2 {
				close(allDone)
			}
			return nil
		}, rx.AutoSaveOptions[string]{
			Equal: func(a, b string) bool { return a == b },
		})

		doc.Set("v1")
		select {
		case <-firstStarted:
		case <-time.After(time.Second):
			t.Fatalf("first save did not start")
		}

		// Emit multiple edits while save #1 is in flight -> must coalesce into ONE trailing save with "v4".
		doc.Set("v2")
		doc.Set("v3")
		doc.Set("v4")

		close(releaseFirst)

		select {
		case <-allDone:
		case <-time.After(time.Second):
			t.Fatalf("trailing save did not complete")
		}

		// Wait for status publication to complete.
		synctest.Wait()

		if maxInFlight.Load() != 1 {
			t.Fatalf("max concurrent saves = %d, want 1", maxInFlight.Load())
		}
		mu.Lock()
		defer mu.Unlock()
		if len(saved) != 2 || saved[0] != "v1" || saved[1] != "v4" {
			t.Fatalf("saved = %v, want [v1 v4]", saved)
		}
		if ctrl.Status(rx.Untracked()) != rx.AutoSaveSaved {
			t.Fatalf("final status = %v, want saved", ctrl.Status(rx.Untracked()))
		}
		if ctrl.IsDirty(rx.Untracked()) {
			t.Fatalf("final Dirty = true, want false")
		}
	})
}

func TestAutoSaveDisposeCleanup(t *testing.T) {
	t.Run("cancels pending debounce on dispose", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			doc := rx.New("v0")
			var saves atomic.Int32

			_ = rx.AutoSave(ctx, doc.Get, 35*time.Millisecond, func(_ context.Context, _ string) error {
				saves.Add(1)
				return nil
			})

			doc.Set("v1")
			owner.Dispose()
			time.Sleep(70 * time.Millisecond)
			if saves.Load() != 0 {
				t.Fatalf("save ran after Owner.Dispose: %d", saves.Load())
			}
		})
	})

	t.Run("cancels in-flight save context on dispose", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			doc := rx.New("v0")
			started := make(chan struct{})
			saveCtxCancelled := make(chan struct{})
			var onSavedOrErr atomic.Int32

			_ = rx.AutoSave(ctx, doc.Get, 10*time.Millisecond, func(saveCtx context.Context, _ string) error {
				close(started)
				<-saveCtx.Done()
				close(saveCtxCancelled)
				return saveCtx.Err()
			}, rx.AutoSaveOptions[string]{
				OnSaved: func(_ string, _ time.Time) { onSavedOrErr.Add(1) },
				OnError: func(_ error) { onSavedOrErr.Add(1) },
			})

			doc.Set("v1")
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatalf("save did not start")
			}

			owner.Dispose()
			select {
			case <-saveCtxCancelled:
			case <-time.After(time.Second):
				t.Fatalf("in-flight save context was not cancelled on Owner.Dispose")
			}
			time.Sleep(30 * time.Millisecond)
			if onSavedOrErr.Load() != 0 {
				t.Fatalf("callbacks fired after Owner.Dispose: %d", onSavedOrErr.Load())
			}
		})
	})
}

func TestAutoSaveReentrantSaveNowAndFlush(t *testing.T) {
	t.Run("SaveNow inside OnError does not deadlock and retries cleanly", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			doc := rx.New("v0")
			boom := errors.New("transient failure")
			var attempts atomic.Int32
			var onErrCalls atomic.Int32
			var ctrl *rx.AutoSaveController[string]

			ctrl = rx.AutoSave(ctx, doc.Get, 50*time.Millisecond, func(_ context.Context, _ string) error {
				if attempts.Add(1) == 1 {
					return boom
				}
				return nil
			}, rx.AutoSaveOptions[string]{
				OnError: func(_ error) {
					if onErrCalls.Add(1) == 1 {
						ctrl.SaveNow()
					}
				},
			})

			done := make(chan struct{})
			go func() {
				defer close(done)
				doc.Set("v1")
				ctrl.Flush()
			}()

			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("deadlock calling SaveNow() inside OnError")
			}

			if attempts.Load() != 2 {
				t.Fatalf("save attempts = %d, want 2", attempts.Load())
			}
			if ctrl.Status(rx.Untracked()) != rx.AutoSaveSaved {
				t.Fatalf("final status = %v, want saved", ctrl.Status(rx.Untracked()))
			}
			if ctrl.IsDirty(rx.Untracked()) {
				t.Fatal("final Dirty = true, want false")
			}
		})
	})

	t.Run("SaveNow inside OnError with queued save does not deadlock", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			doc := rx.New("v0")
			boom := errors.New("transient failure")
			firstStarted := make(chan struct{})
			releaseFirst := make(chan struct{})
			var (
				mu       sync.Mutex
				saved    []string
				attempts atomic.Int32
				ctrl     *rx.AutoSaveController[string]
			)

			ctrl = rx.AutoSave(ctx, doc.Get, 10*time.Millisecond, func(_ context.Context, v string) error {
				n := attempts.Add(1)
				if n == 1 {
					close(firstStarted)
					<-releaseFirst
					return boom
				}
				mu.Lock()
				saved = append(saved, v)
				mu.Unlock()
				return nil
			}, rx.AutoSaveOptions[string]{
				OnError: func(_ error) {
					doc.Set("v3-retry")
					ctrl.SaveNow()
				},
			})

			doc.Set("v1")
			select {
			case <-firstStarted:
			case <-time.After(2 * time.Second):
				t.Fatal("first save did not start")
			}
			// Queue a trailing edit while save #1 is in flight, then let save #1 fail.
			doc.Set("v2")
			close(releaseFirst)

			synctest.Wait()
			if ctrl.Status(rx.Untracked()) != rx.AutoSaveSaved {
				t.Fatalf("final status = %v, want saved", ctrl.Status(rx.Untracked()))
			}
			mu.Lock()
			gotSaved := append([]string(nil), saved...)
			mu.Unlock()
			if len(gotSaved) == 0 || gotSaved[len(gotSaved)-1] != "v3-retry" {
				t.Fatalf("saved = %v, want final save v3-retry", gotSaved)
			}
		})
	})

	t.Run("Flush inside WatchSync on AutoSaveSaved does not deadlock", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, owner := rx.NewRootContext(context.Background())
			defer owner.Dispose()

			doc := rx.New("v0")
			var (
				mu    sync.Mutex
				saved []string
			)
			ctrl := rx.AutoSave(ctx, doc.Get, 50*time.Millisecond, func(_ context.Context, v string) error {
				mu.Lock()
				saved = append(saved, v)
				mu.Unlock()
				return nil
			}, rx.AutoSaveOptions[string]{
				Equal: func(a, b string) bool { return a == b },
			})

			var savedCount atomic.Int32
			rx.WatchSync(ctx, func(tr *rx.Track) {
				st := ctrl.Status(tr)
				if st == rx.AutoSaveSaved {
					n := savedCount.Add(1)
					if n == 1 {
						// Mutate + Flush re-entrantly from AutoSaveSaved watcher.
						doc.Set("v2")
						ctrl.Flush()
					} else {
						// Clean re-entrant Flush on AutoSaveSaved must also not deadlock or extra-save.
						ctrl.Flush()
					}
				}
			})

			done := make(chan struct{})
			go func() {
				defer close(done)
				doc.Set("v1")
				ctrl.Flush()
			}()

			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("deadlock calling Flush() inside WatchSync on AutoSaveSaved")
			}

			mu.Lock()
			gotSaved := append([]string(nil), saved...)
			mu.Unlock()
			if len(gotSaved) != 2 || gotSaved[0] != "v1" || gotSaved[1] != "v2" {
				t.Fatalf("saved = %v, want [v1 v2]", gotSaved)
			}
			if ctrl.Status(rx.Untracked()) != rx.AutoSaveSaved {
				t.Fatalf("final status = %v, want saved", ctrl.Status(rx.Untracked()))
			}
		})
	})
}
