package rxmodel_test

import (
	"context"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/formal/rxmodel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestConcurrentSubscribeConvergenceAgainstModel verifies that when background
// goroutines mutate signals concurrently with first-time and dynamic-branch
// subscriptions (Signal.Get, Memo.Get, Selector.Is), every alive reactive
// computation converges after quiescence to the exact denotational state
// computed by rxmodel.Model with zero lost wakeups.
func TestConcurrentSubscribeConvergenceAgainstModel(t *testing.T) {
	rng := rand.New(rand.NewSource(0x51A7E105))
	const rounds = 200

	for round := 0; round < rounds; round++ {
		targetA := 1 + rng.Intn(50)
		targetB := 1 + rng.Intn(50)
		selTarget := 1 + rng.Intn(4)
		delayA := (round % 8) * 6
		delayB := ((round + 3) % 8) * 6

		ctxA, rootA := rx.NewRootContext(context.Background())
		ctxB, rootB := rx.NewRootContext(context.Background())

		sigA := rx.New(0)
		sigB := rx.New(0)
		cond := rx.New(0)
		selKey := rx.New(0)

		memoA := rx.NewMemo(ctxA, func(tr *rx.Track) int {
			return sigA.Get(tr)*2 + sigB.Get(tr)
		})
		memoB := rx.NewMemo(ctxB, func(tr *rx.Track) int {
			if cond.Get(tr) == 0 {
				return sigA.Get(tr) + 1
			}
			return memoA.Get(tr) + sigB.Get(tr)
		})
		sel := rx.NewSelector(ctxA, selKey.Get)

		var obsDirect, obsCrossMemo atomic.Int64
		var obsSel atomic.Bool

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			var spin int
			for i := 0; i < delayA; i++ {
				spin += i
			}
			_ = spin
			sigA.Set(targetA)
			cond.Set(1)
		}()
		go func() {
			defer wg.Done()
			<-start
			var spin int
			for i := 0; i < delayB; i++ {
				spin += i
			}
			_ = spin
			sigB.Set(targetB)
			selKey.Set(selTarget)
			_ = memoA.Peek()
		}()

		close(start)
		rx.WatchSync(ctxA, func(tr *rx.Track) {
			obsDirect.Store(int64(sigA.Get(tr) + sigB.Get(tr)))
		})
		rx.WatchSync(ctxB, func(tr *rx.Track) {
			obsCrossMemo.Store(int64(memoB.Get(tr)))
			obsSel.Store(sel.IsSelected(tr, selTarget))
		})

		wg.Wait()
		rootA.Runtime().Flush()
		rootB.Runtime().Flush()

		// Compute the exact formal reference output via rxmodel.Model for the
		// quiescent signal snapshot (sigA=targetA, sigB=targetB, cond=1).
		m := rxmodel.NewModel()
		rootM := m.RootOwner()
		mA := m.NewSignal(targetA)
		mB := m.NewSignal(targetB)
		mCond := m.NewSignal(1)
		mMemoA := m.NewMemo(rootM, func(tr *rxmodel.TrackCtx) int {
			return tr.GetSignal(mA)*2 + tr.GetSignal(mB)
		})
		mMemoB := m.NewMemo(rootM, func(tr *rxmodel.TrackCtx) int {
			if tr.GetSignal(mCond) == 0 {
				return tr.GetSignal(mA) + 1
			}
			return tr.GetMemo(mMemoA) + tr.GetSignal(mB)
		})
		var wantDirect, wantCrossMemo int
		if _, err := m.WatchSync(rootM, func(tr *rxmodel.TrackCtx) {
			wantDirect = tr.GetSignal(mA) + tr.GetSignal(mB)
			wantCrossMemo = tr.GetMemo(mMemoB)
		}); err != nil {
			t.Fatalf("round %d: model WatchSync error: %v", round, err)
		}
		if err := m.VerifyInvariants(); err != nil {
			t.Fatalf("round %d: model VerifyInvariants error: %v", round, err)
		}

		gotDirect := int(obsDirect.Load())
		gotCrossMemo := int(obsCrossMemo.Load())
		gotSel := obsSel.Load()
		rootB.Dispose()
		rootA.Dispose()

		if gotDirect != wantDirect {
			t.Fatalf("round %d: direct watch got %d, want %d", round, gotDirect, wantDirect)
		}
		if gotCrossMemo != wantCrossMemo {
			t.Fatalf("round %d: cross-runtime memo watch got %d, want %d", round, gotCrossMemo, wantCrossMemo)
		}
		if !gotSel {
			t.Fatalf("round %d: selector watch got false for key %d, want true", round, selTarget)
		}
	}
}
