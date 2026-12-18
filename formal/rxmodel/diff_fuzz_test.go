package rxmodel_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/formal/rxmodel"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// canonEvent is the canonical, engine-agnostic observation record compared
// between rxmodel.Model and real gowebframewerks/rx.
type canonEvent struct {
	kind  string // "memo", "watch", "comp_cleanup", "owner_cleanup"
	id    int
	label string
	vals  []int
}

func (e canonEvent) String() string {
	if e.label != "" {
		return fmt.Sprintf("%s(id=%d,label=%q)", e.kind, e.id, e.label)
	}
	return fmt.Sprintf("%s(id=%d,vals=%v)", e.kind, e.id, e.vals)
}

func assertLogsEqual(t testing.TB, contextMsg string, modelLog, rxLog []canonEvent) {
	t.Helper()
	if reflect.DeepEqual(modelLog, rxLog) {
		return
	}
	t.Fatalf("%s: DIVERGENCE between formal model and real rx!\n  model (%d events): %v\n  rx    (%d events): %v",
		contextMsg, len(modelLog), modelLog, len(rxLog), rxLog)
}

func assertNoErr(t testing.TB, contextMsg string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: unexpected error: %v", contextMsg, err)
	}
}

// ============================================================================
// 1. Targeted Formal Model vs Real rx Verification Tests
// ============================================================================

func TestFormalModelBasicDiamondsAndCleanup(t *testing.T) {
	t.Run("ClassicDiamond_A_BC_D", func(t *testing.T) {
		// Diamond: A -> B (= A*2), C (= A+10) -> D (= B + C + A)
		m := rxmodel.NewModel()
		rootM := m.RootOwner()
		ctx, rootR := rx.NewRootContext(context.Background())
		defer rootR.Dispose()

		var modelLog, rxLog []canonEvent

		aM := m.NewSignal(1)
		aR := rx.New(1)

		bM := m.NewMemo(rootM, func(tr *rxmodel.TrackCtx) int {
			v := tr.GetSignal(aM) * 2
			modelLog = append(modelLog, canonEvent{kind: "memo", id: 0, vals: []int{v}})
			return v
		})
		bR := rx.NewMemo(ctx, func(tr *rx.Track) int {
			v := aR.Get(tr) * 2
			rxLog = append(rxLog, canonEvent{kind: "memo", id: 0, vals: []int{v}})
			return v
		})

		cM := m.NewMemo(rootM, func(tr *rxmodel.TrackCtx) int {
			v := tr.GetSignal(aM) + 10
			modelLog = append(modelLog, canonEvent{kind: "memo", id: 1, vals: []int{v}})
			return v
		})
		cR := rx.NewMemo(ctx, func(tr *rx.Track) int {
			v := aR.Get(tr) + 10
			rxLog = append(rxLog, canonEvent{kind: "memo", id: 1, vals: []int{v}})
			return v
		})

		_, err := m.WatchSync(rootM, func(tr *rxmodel.TrackCtx) {
			av := tr.GetSignal(aM)
			bv := tr.GetMemo(bM)
			cv := tr.GetMemo(cM)
			if bv != av*2 || cv != av+10 {
				t.Fatalf("model glitch: a=%d b=%d c=%d", av, bv, cv)
			}
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 0, vals: []int{av, bv, cv, av + bv + cv}})
		})
		assertNoErr(t, "model WatchSync", err)

		rx.WatchSync(ctx, func(tr *rx.Track) {
			av := aR.Get(tr)
			bv := bR.Get(tr)
			cv := cR.Get(tr)
			if bv != av*2 || cv != av+10 {
				t.Fatalf("rx glitch: a=%d b=%d c=%d", av, bv, cv)
			}
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 0, vals: []int{av, bv, cv, av + bv + cv}})
		})
		assertLogsEqual(t, "initial diamond", modelLog, rxLog)

		for _, next := range []int{2, 2, 5, -3, 0} {
			assertNoErr(t, "model SetSignal", m.SetSignal(aM, next))
			aR.Set(next)
			assertLogsEqual(t, fmt.Sprintf("after Set(%d)", next), modelLog, rxLog)
		}
		assertNoErr(t, "model VerifyInvariants", m.VerifyInvariants())
	})

	t.Run("MultiLevelDiamondAndTopoOrder", func(t *testing.T) {
		// S -> M1 (S+1), M2 (S*3) -> M3 (M1+M2) -> W_deep(depth 2), W_mid1(depth 1, cid earlier),
		// W_mid2(depth 1, cid later), W_root(depth 0)
		m := rxmodel.NewModel()
		o0M := m.RootOwner()
		o1M := m.NewChildOwner(o0M)
		o2M := m.NewChildOwner(o1M)

		ctx0, o0R := rx.NewRootContext(context.Background())
		defer o0R.Dispose()
		o1R := rx.NewChildOwner(o0R)
		ctx1 := rx.WithOwner(ctx0, o1R)
		o2R := rx.NewChildOwner(o1R)
		ctx2 := rx.WithOwner(ctx1, o2R)

		var modelLog, rxLog []canonEvent

		sM := m.NewSignal(1)
		sR := rx.New(1)

		m1M := m.NewMemo(o0M, func(tr *rxmodel.TrackCtx) int { return tr.GetSignal(sM) + 1 })
		m1R := rx.NewMemo(ctx0, func(tr *rx.Track) int { return sR.Get(tr) + 1 })

		m2M := m.NewMemo(o0M, func(tr *rxmodel.TrackCtx) int { return tr.GetSignal(sM) * 3 })
		m2R := rx.NewMemo(ctx0, func(tr *rx.Track) int { return sR.Get(tr) * 3 })

		m3M := m.NewMemo(o1M, func(tr *rxmodel.TrackCtx) int { return tr.GetMemo(m1M) + tr.GetMemo(m2M) })
		m3R := rx.NewMemo(ctx1, func(tr *rx.Track) int { return m1R.Get(tr) + m2R.Get(tr) })

		// Register watches intentionally in reverse depth order to prove heap orders by (depth ASC, cid ASC)!
		_, err := m.WatchSync(o2M, func(tr *rxmodel.TrackCtx) {
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 2, vals: []int{tr.GetSignal(sM), tr.GetMemo(m3M)}})
		})
		assertNoErr(t, "w2", err)
		rx.WatchSync(ctx2, func(tr *rx.Track) {
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 2, vals: []int{sR.Get(tr), m3R.Get(tr)}})
		})

		_, err = m.WatchSync(o1M, func(tr *rxmodel.TrackCtx) {
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 10, vals: []int{tr.GetMemo(m3M)}})
		})
		assertNoErr(t, "w10", err)
		rx.WatchSync(ctx1, func(tr *rx.Track) {
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 10, vals: []int{m3R.Get(tr)}})
		})

		_, err = m.WatchSync(o1M, func(tr *rxmodel.TrackCtx) {
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 11, vals: []int{tr.GetMemo(m1M), tr.GetMemo(m3M)}})
		})
		assertNoErr(t, "w11", err)
		rx.WatchSync(ctx1, func(tr *rx.Track) {
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 11, vals: []int{m1R.Get(tr), m3R.Get(tr)}})
		})

		_, err = m.WatchSync(o0M, func(tr *rxmodel.TrackCtx) {
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 0, vals: []int{tr.GetSignal(sM), tr.GetMemo(m2M)}})
		})
		assertNoErr(t, "w0", err)
		rx.WatchSync(ctx0, func(tr *rx.Track) {
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 0, vals: []int{sR.Get(tr), m2R.Get(tr)}})
		})

		assertLogsEqual(t, "initial multi-level", modelLog, rxLog)
		modelLog, rxLog = nil, nil

		assertNoErr(t, "Set(4)", m.SetSignal(sM, 4))
		sR.Set(4)
		assertLogsEqual(t, "flush order (depth ASC, cid ASC)", modelLog, rxLog)

		// Verify exact expected topological order: id 0 (depth 0), id 10 (depth 1, older), id 11 (depth 1, newer), id 2 (depth 2)
		wantOrder := []int{0, 10, 11, 2}
		if len(modelLog) != len(wantOrder) {
			t.Fatalf("expected %d watch executions, got %d: %v", len(wantOrder), len(modelLog), modelLog)
		}
		for i, wid := range wantOrder {
			if modelLog[i].id != wid {
				t.Fatalf("flush[%d] ran watch %d, want watch %d (full=%v)", i, modelLog[i].id, wid, modelLog)
			}
		}
		assertNoErr(t, "VerifyInvariants", m.VerifyInvariants())
	})

	t.Run("DynamicBranchSwitchingUnlinksStaleEdges", func(t *testing.T) {
		m := rxmodel.NewModel()
		rootM := m.RootOwner()
		ctx, rootR := rx.NewRootContext(context.Background())
		defer rootR.Dispose()

		var modelLog, rxLog []canonEvent

		condM, leftM, rightM := m.NewSignal(0), m.NewSignal(10), m.NewSignal(100)
		condR, leftR, rightR := rx.New(0), rx.New(10), rx.New(100)

		dynM := m.NewMemo(rootM, func(tr *rxmodel.TrackCtx) int {
			var v int
			if tr.GetSignal(condM) == 0 {
				v = tr.GetSignal(leftM)
			} else {
				v = tr.GetSignal(rightM)
			}
			modelLog = append(modelLog, canonEvent{kind: "memo", id: 0, vals: []int{v}})
			return v
		})
		dynR := rx.NewMemo(ctx, func(tr *rx.Track) int {
			var v int
			if condR.Get(tr) == 0 {
				v = leftR.Get(tr)
			} else {
				v = rightR.Get(tr)
			}
			rxLog = append(rxLog, canonEvent{kind: "memo", id: 0, vals: []int{v}})
			return v
		})

		_, err := m.WatchSync(rootM, func(tr *rxmodel.TrackCtx) {
			v := tr.GetMemo(dynM)
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 0, vals: []int{v}})
		})
		assertNoErr(t, "watch", err)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			v := dynR.Get(tr)
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 0, vals: []int{v}})
		})
		assertLogsEqual(t, "initial branch=left", modelLog, rxLog)

		// Mutate inactive right branch -> must NOT trigger memo or watch!
		before := len(modelLog)
		assertNoErr(t, "set right inactive", m.SetSignal(rightM, 200))
		rightR.Set(200)
		assertLogsEqual(t, "inactive right set", modelLog, rxLog)
		if len(modelLog) != before {
			t.Fatalf("inactive branch change triggered re-execution: %v", modelLog[before:])
		}

		// Flip cond -> 1 (switches to right branch and unsubscribes left!)
		assertNoErr(t, "flip cond=1", m.SetSignal(condM, 1))
		condR.Set(1)
		assertLogsEqual(t, "after flip cond=1", modelLog, rxLog)

		// Mutate now-inactive left branch -> must NOT trigger memo or watch!
		before = len(modelLog)
		assertNoErr(t, "set left stale", m.SetSignal(leftM, 999))
		leftR.Set(999)
		assertLogsEqual(t, "stale left set", modelLog, rxLog)
		if len(modelLog) != before {
			t.Fatalf("stale branch edge was not unlinked: %v", modelLog[before:])
		}

		// Mutate active right branch -> triggers memo and watch!
		assertNoErr(t, "set right active", m.SetSignal(rightM, 250))
		rightR.Set(250)
		assertLogsEqual(t, "active right set", modelLog, rxLog)
		assertNoErr(t, "VerifyInvariants", m.VerifyInvariants())
	})

	t.Run("NestedBatchCoalescingAndEarlyCutoff", func(t *testing.T) {
		m := rxmodel.NewModel()
		rootM := m.RootOwner()
		ctx, rootR := rx.NewRootContext(context.Background())
		defer rootR.Dispose()

		var modelLog, rxLog []canonEvent

		sM := m.NewSignal(0)
		sR := rx.New(0)

		parityM := m.NewMemo(rootM, func(tr *rxmodel.TrackCtx) int {
			v := tr.GetSignal(sM) % 2
			modelLog = append(modelLog, canonEvent{kind: "memo", id: 0, vals: []int{v}})
			return v
		})
		parityR := rx.NewMemo(ctx, func(tr *rx.Track) int {
			v := sR.Get(tr) % 2
			rxLog = append(rxLog, canonEvent{kind: "memo", id: 0, vals: []int{v}})
			return v
		})

		_, err := m.WatchSync(rootM, func(tr *rxmodel.TrackCtx) {
			v := tr.GetMemo(parityM)
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 0, vals: []int{v}})
		})
		assertNoErr(t, "watch parity", err)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			v := parityR.Get(tr)
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 0, vals: []int{v}})
		})
		assertLogsEqual(t, "initial parity", modelLog, rxLog)

		// Early cutoff: 0 -> 2 keeps parity 0 -> memo recomputes, watch MUST skip!
		modelLog, rxLog = nil, nil
		assertNoErr(t, "set 2", m.SetSignal(sM, 2))
		sR.Set(2)
		assertLogsEqual(t, "early cutoff 0->2", modelLog, rxLog)
		if len(modelLog) != 1 || modelLog[0].kind != "memo" {
			t.Fatalf("expected only memo eval and watch cutoff skip, got %v", modelLog)
		}

		// Nested batch: 2 -> 3 -> 5 -> 4 (final parity is 0 == 0 -> early cutoff!)
		modelLog, rxLog = nil, nil
		assertNoErr(t, "outer batch", m.Batch(func() {
			assertNoErr(t, "s=3", m.SetSignal(sM, 3))
			assertNoErr(t, "inner batch", m.Batch(func() {
				assertNoErr(t, "s=5", m.SetSignal(sM, 5))
			}))
			// Still inside outer batch -> nothing should have flushed!
			if len(modelLog) != 0 {
				t.Fatalf("flushed prematurely inside batch: %v", modelLog)
			}
			assertNoErr(t, "s=4", m.SetSignal(sM, 4))
		}))
		rx.Batch(ctx, func() {
			sR.Set(3)
			rx.Batch(ctx, func() {
				sR.Set(5)
			})
			if len(rxLog) != 0 {
				t.Fatalf("rx flushed prematurely inside batch: %v", rxLog)
			}
			sR.Set(4)
		})
		assertLogsEqual(t, "nested batch early cutoff", modelLog, rxLog)

		// Nested batch changing parity 4 -> 5 -> 7 (final parity 1 -> single watch run!)
		modelLog, rxLog = nil, nil
		assertNoErr(t, "outer batch 2", m.Batch(func() {
			assertNoErr(t, "s=5", m.SetSignal(sM, 5))
			assertNoErr(t, "s=7", m.SetSignal(sM, 7))
		}))
		rx.Batch(ctx, func() {
			sR.Set(5)
			sR.Set(7)
		})
		assertLogsEqual(t, "nested batch single flush", modelLog, rxLog)
		if len(modelLog) != 2 || modelLog[0].kind != "memo" || modelLog[1].kind != "watch" {
			t.Fatalf("expected 1 memo + 1 watch after coalesced batch, got %v", modelLog)
		}
		assertNoErr(t, "VerifyInvariants", m.VerifyInvariants())
	})

	t.Run("MidFlushOwnerDisposalAndLIFOCleanup", func(t *testing.T) {
		m := rxmodel.NewModel()
		rootM := m.RootOwner()
		childM := m.NewChildOwner(rootM)
		grandM := m.NewChildOwner(childM)

		ctxRoot, rootR := rx.NewRootContext(context.Background())
		defer rootR.Dispose()
		childR := rx.NewChildOwner(rootR)
		ctxChild := rx.WithOwner(ctxRoot, childR)
		grandR := rx.NewChildOwner(childR)
		ctxGrand := rx.WithOwner(ctxChild, grandR)

		var modelLog, rxLog []canonEvent

		sM := m.NewSignal(0)
		sR := rx.New(0)

		m.OnOwnerCleanup(childM, "child-o1", func() { modelLog = append(modelLog, canonEvent{kind: "owner_cleanup", id: 1, label: "child-o1"}) })
		m.OnOwnerCleanup(childM, "child-o2", func() { modelLog = append(modelLog, canonEvent{kind: "owner_cleanup", id: 1, label: "child-o2"}) })
		m.OnOwnerCleanup(grandM, "grand-o1", func() { modelLog = append(modelLog, canonEvent{kind: "owner_cleanup", id: 2, label: "grand-o1"}) })
		m.OnOwnerCleanup(grandM, "grand-o2", func() { modelLog = append(modelLog, canonEvent{kind: "owner_cleanup", id: 2, label: "grand-o2"}) })

		childR.OnCleanup(func() { rxLog = append(rxLog, canonEvent{kind: "owner_cleanup", id: 1, label: "child-o1"}) })
		childR.OnCleanup(func() { rxLog = append(rxLog, canonEvent{kind: "owner_cleanup", id: 1, label: "child-o2"}) })
		grandR.OnCleanup(func() { rxLog = append(rxLog, canonEvent{kind: "owner_cleanup", id: 2, label: "grand-o1"}) })
		grandR.OnCleanup(func() { rxLog = append(rxLog, canonEvent{kind: "owner_cleanup", id: 2, label: "grand-o2"}) })

		// Depth-0 watch disposes childM/childR mid-flush when s == 1!
		_, err := m.WatchSync(rootM, func(tr *rxmodel.TrackCtx) {
			v := tr.GetSignal(sM)
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 0, vals: []int{v}})
			tr.OnCleanup("w0-c1", func() { modelLog = append(modelLog, canonEvent{kind: "comp_cleanup", id: 0, label: "w0-c1"}) })
			tr.OnCleanup("w0-c2", func() { modelLog = append(modelLog, canonEvent{kind: "comp_cleanup", id: 0, label: "w0-c2"}) })
			if v == 1 {
				assertNoErr(t, "mid-flush dispose", m.DisposeOwner(childM))
			}
		})
		assertNoErr(t, "w0", err)
		rx.WatchSync(ctxRoot, func(tr *rx.Track) {
			v := sR.Get(tr)
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 0, vals: []int{v}})
			tr.OnCleanup(func() { rxLog = append(rxLog, canonEvent{kind: "comp_cleanup", id: 0, label: "w0-c1"}) })
			tr.OnCleanup(func() { rxLog = append(rxLog, canonEvent{kind: "comp_cleanup", id: 0, label: "w0-c2"}) })
			if v == 1 {
				childR.Dispose()
			}
		})

		// Depth-1 and Depth-2 watches also subscribed to s; both are queued when s changes to 1,
		// but MUST NOT execute because depth-0 watch disposes child before their turn!
		_, err = m.WatchSync(childM, func(tr *rxmodel.TrackCtx) {
			v := tr.GetSignal(sM)
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 1, vals: []int{v}})
			tr.OnCleanup("w1-c1", func() { modelLog = append(modelLog, canonEvent{kind: "comp_cleanup", id: 1, label: "w1-c1"}) })
			tr.OnCleanup("w1-c2", func() { modelLog = append(modelLog, canonEvent{kind: "comp_cleanup", id: 1, label: "w1-c2"}) })
		})
		assertNoErr(t, "w1", err)
		rx.WatchSync(ctxChild, func(tr *rx.Track) {
			v := sR.Get(tr)
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 1, vals: []int{v}})
			tr.OnCleanup(func() { rxLog = append(rxLog, canonEvent{kind: "comp_cleanup", id: 1, label: "w1-c1"}) })
			tr.OnCleanup(func() { rxLog = append(rxLog, canonEvent{kind: "comp_cleanup", id: 1, label: "w1-c2"}) })
		})

		_, err = m.WatchSync(grandM, func(tr *rxmodel.TrackCtx) {
			v := tr.GetSignal(sM)
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 2, vals: []int{v}})
			tr.OnCleanup("w2-c1", func() { modelLog = append(modelLog, canonEvent{kind: "comp_cleanup", id: 2, label: "w2-c1"}) })
		})
		assertNoErr(t, "w2", err)
		rx.WatchSync(ctxGrand, func(tr *rx.Track) {
			v := sR.Get(tr)
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 2, vals: []int{v}})
			tr.OnCleanup(func() { rxLog = append(rxLog, canonEvent{kind: "comp_cleanup", id: 2, label: "w2-c1"}) })
		})
		assertLogsEqual(t, "initial before mid-flush dispose", modelLog, rxLog)

		// Trigger s=1: w0 runs cleanups LIFO, executes, disposes child->grand cascading LIFO,
		// and w1 & w2 MUST NOT execute!
		modelLog, rxLog = nil, nil
		assertNoErr(t, "set s=1", m.SetSignal(sM, 1))
		sR.Set(1)
		assertLogsEqual(t, "mid-flush disposal & LIFO cleanup", modelLog, rxLog)

		for _, ev := range modelLog {
			if ev.kind == "watch" && (ev.id == 1 || ev.id == 2) {
				t.Fatalf("disposed watch %d executed mid-flush! log=%v", ev.id, modelLog)
			}
		}

		// Subsequent s=2 only runs w0.
		modelLog, rxLog = nil, nil
		assertNoErr(t, "set s=2", m.SetSignal(sM, 2))
		sR.Set(2)
		assertLogsEqual(t, "post-disposal s=2", modelLog, rxLog)
		assertNoErr(t, "VerifyInvariants", m.VerifyInvariants())
	})

	t.Run("InWatchWriteAndCycleDetection", func(t *testing.T) {
		// 1. Converging in-watch write (inbox buffering + multi-wave flush)
		m := rxmodel.NewModel()
		rootM := m.RootOwner()
		ctx, rootR := rx.NewRootContext(context.Background())
		defer rootR.Dispose()

		var modelLog, rxLog []canonEvent
		sM := m.NewSignal(0)
		sR := rx.New(0)

		_, err := m.WatchSync(rootM, func(tr *rxmodel.TrackCtx) {
			v := tr.GetSignal(sM)
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 0, vals: []int{v}})
			if v > 0 && v < 4 {
				assertNoErr(t, "in-watch set", m.SetSignal(sM, v+1))
			}
		})
		assertNoErr(t, "converging watch", err)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			v := sR.Get(tr)
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 0, vals: []int{v}})
			if v > 0 && v < 4 {
				sR.Set(v + 1)
			}
		})
		assertNoErr(t, "trigger s=1", m.SetSignal(sM, 1))
		sR.Set(1)
		assertLogsEqual(t, "converging in-watch write", modelLog, rxLog)
		assertNoErr(t, "VerifyInvariants", m.VerifyInvariants())

		// 2. Non-terminating cycle -> FW-RX-CYCLE in rx vs ErrCycle in rxmodel.Model
		cm := rxmodel.NewModel()
		cRootM := cm.RootOwner()
		cCtx, cRootR := rx.NewRootContext(context.Background())
		defer cRootR.Dispose()

		csM := cm.NewSignal(0)
		csR := rx.New(0)

		_, err = cm.WatchSync(cRootM, func(tr *rxmodel.TrackCtx) {
			v := tr.GetSignal(csM)
			if v > 0 {
				_ = cm.SetSignal(csM, v+1)
			}
		})
		assertNoErr(t, "cycle watch init", err)
		rx.WatchSync(cCtx, func(tr *rx.Track) {
			v := csR.Get(tr)
			if v > 0 {
				csR.Set(v + 1)
			}
		})

		modelErr := cm.SetSignal(csM, 1)
		if !errors.Is(modelErr, rxmodel.ErrCycle) || !cm.CycleDetected() {
			t.Fatalf("expected rxmodel.ErrCycle, got err=%v cycleDetected=%v", modelErr, cm.CycleDetected())
		}

		var gotCode errcode.Code
		func() {
			defer func() {
				if r := recover(); r != nil {
					if e, ok := r.(error); ok {
						gotCode, _ = errcode.CodeOf(e)
					}
				}
			}()
			csR.Set(1)
		}()
		if gotCode != errcode.RXCycle {
			t.Fatalf("expected rx panic code %q, got %q", errcode.RXCycle, gotCode)
		}
	})

	t.Run("SelfDisposeDuringWatchExecution", func(t *testing.T) {
		m := rxmodel.NewModel()
		rootM := m.RootOwner()
		childM := m.NewChildOwner(rootM)
		ctxRoot, rootR := rx.NewRootContext(context.Background())
		defer rootR.Dispose()
		childR := rx.NewChildOwner(rootR)
		ctxChild := rx.WithOwner(ctxRoot, childR)

		var modelLog, rxLog []canonEvent
		sM := m.NewSignal(0)
		sR := rx.New(0)

		m.OnOwnerCleanup(childM, "child-owner-cleanup", func() {
			modelLog = append(modelLog, canonEvent{kind: "owner_cleanup", id: 1, label: "child-owner-cleanup"})
		})
		childR.OnCleanup(func() {
			rxLog = append(rxLog, canonEvent{kind: "owner_cleanup", id: 1, label: "child-owner-cleanup"})
		})

		_, err := m.WatchSync(childM, func(tr *rxmodel.TrackCtx) {
			v := tr.GetSignal(sM)
			modelLog = append(modelLog, canonEvent{kind: "watch", id: 0, vals: []int{v}})
			tr.OnCleanup("w0-self-c1", func() {
				modelLog = append(modelLog, canonEvent{kind: "comp_cleanup", id: 0, label: "w0-self-c1"})
			})
			if v == 1 {
				assertNoErr(t, "self dispose", m.DisposeOwner(childM))
			}
		})
		assertNoErr(t, "self watch init", err)
		rx.WatchSync(ctxChild, func(tr *rx.Track) {
			v := sR.Get(tr)
			rxLog = append(rxLog, canonEvent{kind: "watch", id: 0, vals: []int{v}})
			tr.OnCleanup(func() {
				rxLog = append(rxLog, canonEvent{kind: "comp_cleanup", id: 0, label: "w0-self-c1"})
			})
			if v == 1 {
				childR.Dispose()
			}
		})
		assertLogsEqual(t, "before self-dispose", modelLog, rxLog)

		// Trigger self-disposal: owner cleanup runs during Dispose(), then executing comp's
		// deferred finishDispose runs its Track.OnCleanup immediately after execute() returns.
		modelLog, rxLog = nil, nil
		assertNoErr(t, "trigger self-dispose", m.SetSignal(sM, 1))
		sR.Set(1)
		assertLogsEqual(t, "during self-dispose", modelLog, rxLog)

		// Subsequent updates must NOT re-execute the disposed watch.
		modelLog, rxLog = nil, nil
		assertNoErr(t, "after self-dispose", m.SetSignal(sM, 2))
		sR.Set(2)
		assertLogsEqual(t, "after self-dispose", modelLog, rxLog)
		if len(modelLog) != 0 {
			t.Fatalf("expected 0 events after self-dispose, got %v", modelLog)
		}
		assertNoErr(t, "VerifyInvariants", m.VerifyInvariants())
	})
}

// ============================================================================
// 2. Differential Graph Specification & Dual Lockstep Driver
// ============================================================================

type memoExprKind uint8

const (
	exprAdd memoExprKind = iota
	exprSub
	exprMod2
	exprMod3
	exprBranch
	exprBranchMix
	exprKindCount
)

type depSpec struct {
	isMemo bool
	idx    int
}

type memoSpec struct {
	owner      int
	kind       memoExprKind
	condSig    int
	depA       depSpec
	depB       depSpec
	hasCleanup bool
}

type watchSpec struct {
	owner        int
	condSig      int
	hasBranch    bool
	staticDeps   []depSpec
	branchA      depSpec
	branchB      depSpec
	cleanups     int
	disposeOwner int // -1 if none; else owner disposed mid-flush when triggerSig == triggerVal
	triggerSig   int
	triggerVal   int
}

type opKind uint8

const (
	opSetSignal opKind = iota
	opBeginBatch
	opEndBatch
	opPeekMemo
	opDisposeOwner
	opAddOwnerCleanup
	opFlush
	opKindCount
)

type opSpec struct {
	kind   opKind
	target int
	val    int
}

type dagScenario struct {
	ownerParents []int // ownerParents[0] == -1
	initSignals  []int
	memos        []memoSpec
	watches      []watchSpec
	initCleanups []int // owner indices to register initial Owner.OnCleanup on
	ops          []opSpec
}

func isAncestorOrEqual(parents []int, anc, desc int) bool {
	for cur := desc; cur >= 0; cur = parents[cur] {
		if cur == anc {
			return true
		}
	}
	return false
}

// evalIdealMemo computes the pure, glitch-free mathematical value of memo idx
// from an atomic snapshot of current signal values.
func evalIdealMemo(sc *dagScenario, sigVals []int, idx int) int {
	memoCache := make([]int, len(sc.memos))
	computed := make([]bool, len(sc.memos))
	var evalM func(i int) int
	evalDep := func(d depSpec) int {
		if d.isMemo {
			return evalM(d.idx)
		}
		return sigVals[d.idx]
	}
	evalM = func(i int) int {
		if computed[i] {
			return memoCache[i]
		}
		ms := sc.memos[i]
		var res int
		switch ms.kind {
		case exprAdd:
			res = evalDep(ms.depA) + evalDep(ms.depB)
		case exprSub:
			res = evalDep(ms.depA)*2 - evalDep(ms.depB)
		case exprMod2:
			res = evalDep(ms.depA) % 2
		case exprMod3:
			res = (evalDep(ms.depA) + evalDep(ms.depB)) % 3
		case exprBranch:
			if sigVals[ms.condSig]%2 == 0 {
				res = evalDep(ms.depA)
			} else {
				res = evalDep(ms.depB)
			}
		case exprBranchMix:
			if sigVals[ms.condSig]%3 == 0 {
				res = evalDep(ms.depA) + 1
			} else {
				res = evalDep(ms.depB) % 2
			}
		}
		memoCache[i] = res
		computed[i] = true
		return res
	}
	return evalM(idx)
}

func runDiffScenario(t testing.TB, name string, sc *dagScenario) {
	t.Helper()

	m := rxmodel.NewModel()
	ctxRoot, rootR := rx.NewRootContext(context.Background())
	defer rootR.Dispose()

	numOwners := len(sc.ownerParents)
	mOwners := make([]rxmodel.OwnerID, numOwners)
	rOwners := make([]*rx.Owner, numOwners)
	rCtxs := make([]context.Context, numOwners)

	mOwners[0] = m.RootOwner()
	rOwners[0] = rootR
	rCtxs[0] = ctxRoot
	for i := 1; i < numOwners; i++ {
		p := sc.ownerParents[i]
		mOwners[i] = m.NewChildOwner(mOwners[p])
		rOwners[i] = rx.NewChildOwner(rOwners[p])
		rCtxs[i] = rx.WithOwner(rCtxs[p], rOwners[i])
	}

	var modelLog, rxLog []canonEvent
	cleanupCounter := 0

	addOwnerCleanup := func(oid int) {
		cleanupCounter++
		lbl := fmt.Sprintf("oc-%d-%d", oid, cleanupCounter)
		m.OnOwnerCleanup(mOwners[oid], lbl, func() {
			modelLog = append(modelLog, canonEvent{kind: "owner_cleanup", id: oid, label: lbl})
		})
		rOwners[oid].OnCleanup(func() {
			rxLog = append(rxLog, canonEvent{kind: "owner_cleanup", id: oid, label: lbl})
		})
	}
	for _, oid := range sc.initCleanups {
		addOwnerCleanup(oid)
	}

	mSigs := make([]rxmodel.SignalID, len(sc.initSignals))
	rSigs := make([]*rx.Signal[int], len(sc.initSignals))
	for i, initVal := range sc.initSignals {
		mSigs[i] = m.NewSignal(initVal)
		rSigs[i] = rx.New(initVal)
	}

	snapshotModelSigs := func() []int {
		out := make([]int, len(mSigs))
		for i, s := range mSigs {
			out[i] = m.PeekSignal(s)
		}
		return out
	}
	snapshotRxSigs := func() []int {
		out := make([]int, len(rSigs))
		for i, s := range rSigs {
			out[i] = s.Peek()
		}
		return out
	}

	mMemos := make([]rxmodel.MemoID, len(sc.memos))
	rMemos := make([]*rx.Memo[int], len(sc.memos))
	for i := range sc.memos {
		idx := i
		ms := sc.memos[idx]
		mMemos[idx] = m.NewMemo(mOwners[ms.owner], func(tr *rxmodel.TrackCtx) int {
			if ms.hasCleanup {
				lbl := fmt.Sprintf("mc-%d", idx)
				tr.OnCleanup(lbl, func() {
					modelLog = append(modelLog, canonEvent{kind: "comp_cleanup", id: idx, label: lbl})
				})
			}
			readDep := func(d depSpec) int {
				if d.isMemo {
					return tr.GetMemo(mMemos[d.idx])
				}
				return tr.GetSignal(mSigs[d.idx])
			}
			var res int
			switch ms.kind {
			case exprAdd:
				res = readDep(ms.depA) + readDep(ms.depB)
			case exprSub:
				res = readDep(ms.depA)*2 - readDep(ms.depB)
			case exprMod2:
				res = readDep(ms.depA) % 2
			case exprMod3:
				res = (readDep(ms.depA) + readDep(ms.depB)) % 3
			case exprBranch:
				if tr.GetSignal(mSigs[ms.condSig])%2 == 0 {
					res = readDep(ms.depA)
				} else {
					res = readDep(ms.depB)
				}
			case exprBranchMix:
				if tr.GetSignal(mSigs[ms.condSig])%3 == 0 {
					res = readDep(ms.depA) + 1
				} else {
					res = readDep(ms.depB) % 2
				}
			}
			modelLog = append(modelLog, canonEvent{kind: "memo", id: idx, vals: []int{res}})
			return res
		})

		rMemos[idx] = rx.NewMemo(rCtxs[ms.owner], func(tr *rx.Track) int {
			if ms.hasCleanup {
				lbl := fmt.Sprintf("mc-%d", idx)
				tr.OnCleanup(func() {
					rxLog = append(rxLog, canonEvent{kind: "comp_cleanup", id: idx, label: lbl})
				})
			}
			readDep := func(d depSpec) int {
				if d.isMemo {
					return rMemos[d.idx].Get(tr)
				}
				return rSigs[d.idx].Get(tr)
			}
			var res int
			switch ms.kind {
			case exprAdd:
				res = readDep(ms.depA) + readDep(ms.depB)
			case exprSub:
				res = readDep(ms.depA)*2 - readDep(ms.depB)
			case exprMod2:
				res = readDep(ms.depA) % 2
			case exprMod3:
				res = (readDep(ms.depA) + readDep(ms.depB)) % 3
			case exprBranch:
				if rSigs[ms.condSig].Get(tr)%2 == 0 {
					res = readDep(ms.depA)
				} else {
					res = readDep(ms.depB)
				}
			case exprBranchMix:
				if rSigs[ms.condSig].Get(tr)%3 == 0 {
					res = readDep(ms.depA) + 1
				} else {
					res = readDep(ms.depB) % 2
				}
			}
			rxLog = append(rxLog, canonEvent{kind: "memo", id: idx, vals: []int{res}})
			return res
		})
	}

	// Register WatchSync computations on both engines simultaneously.
	for i := range sc.watches {
		wIdx := i
		ws := sc.watches[wIdx]

		_, err := m.WatchSync(mOwners[ws.owner], func(tr *rxmodel.TrackCtx) {
			for c := 0; c < ws.cleanups; c++ {
				lbl := fmt.Sprintf("wc-%d-%d", wIdx, c)
				tr.OnCleanup(lbl, func() {
					modelLog = append(modelLog, canonEvent{kind: "comp_cleanup", id: 100 + wIdx, label: lbl})
				})
			}
			snap := snapshotModelSigs()
			obs := make([]int, 0, len(ws.staticDeps)+2)
			readAndCheck := func(d depSpec) int {
				if d.isMemo {
					v := tr.GetMemo(mMemos[d.idx])
					want := evalIdealMemo(sc, snap, d.idx)
					if v != want {
						t.Fatalf("%s: MODEL GLITCH in watch %d reading memo %d: got %d, want %d (sigs=%v)",
							name, wIdx, d.idx, v, want, snap)
					}
					return v
				}
				return tr.GetSignal(mSigs[d.idx])
			}
			for _, d := range ws.staticDeps {
				obs = append(obs, readAndCheck(d))
			}
			if ws.hasBranch {
				cv := tr.GetSignal(mSigs[ws.condSig])
				obs = append(obs, cv)
				if cv%2 == 0 {
					obs = append(obs, readAndCheck(ws.branchA))
				} else {
					obs = append(obs, readAndCheck(ws.branchB))
				}
			}
			modelLog = append(modelLog, canonEvent{kind: "watch", id: wIdx, vals: obs})
			if ws.disposeOwner >= 0 && snap[ws.triggerSig] == ws.triggerVal && !m.OwnerDisposed(mOwners[ws.disposeOwner]) {
				assertNoErr(t, name+" mid-flush dispose", m.DisposeOwner(mOwners[ws.disposeOwner]))
			}
		})
		assertNoErr(t, fmt.Sprintf("%s init watch %d", name, wIdx), err)

		rx.WatchSync(rCtxs[ws.owner], func(tr *rx.Track) {
			for c := 0; c < ws.cleanups; c++ {
				lbl := fmt.Sprintf("wc-%d-%d", wIdx, c)
				tr.OnCleanup(func() {
					rxLog = append(rxLog, canonEvent{kind: "comp_cleanup", id: 100 + wIdx, label: lbl})
				})
			}
			snap := snapshotRxSigs()
			obs := make([]int, 0, len(ws.staticDeps)+2)
			readAndCheck := func(d depSpec) int {
				if d.isMemo {
					v := rMemos[d.idx].Get(tr)
					want := evalIdealMemo(sc, snap, d.idx)
					if v != want {
						t.Fatalf("%s: REAL RX GLITCH in watch %d reading memo %d: got %d, want %d (sigs=%v)",
							name, wIdx, d.idx, v, want, snap)
					}
					return v
				}
				return rSigs[d.idx].Get(tr)
			}
			for _, d := range ws.staticDeps {
				obs = append(obs, readAndCheck(d))
			}
			if ws.hasBranch {
				cv := rSigs[ws.condSig].Get(tr)
				obs = append(obs, cv)
				if cv%2 == 0 {
					obs = append(obs, readAndCheck(ws.branchA))
				} else {
					obs = append(obs, readAndCheck(ws.branchB))
				}
			}
			rxLog = append(rxLog, canonEvent{kind: "watch", id: wIdx, vals: obs})
			if ws.disposeOwner >= 0 && snap[ws.triggerSig] == ws.triggerVal && !rOwners[ws.disposeOwner].Disposed() {
				rOwners[ws.disposeOwner].Dispose()
			}
		})

		assertNoErr(t, fmt.Sprintf("%s invariants after init watch %d", name, wIdx), m.VerifyInvariants())
		assertLogsEqual(t, fmt.Sprintf("%s after init watch %d", name, wIdx), modelLog, rxLog)
	}

	// Execute operation stream recursively so arbitrary nested Batch blocks match 1:1.
	var execOps func(start, batchDepth int) int
	execOps = func(start, batchDepth int) int {
		for i := start; i < len(sc.ops); {
			op := sc.ops[i]
			switch op.kind {
			case opBeginBatch:
				if batchDepth >= 3 {
					i++
					continue
				}
				nextIdx := i + 1
				rx.Batch(ctxRoot, func() {
					m.BeginBatch()
					nextIdx = execOps(i+1, batchDepth+1)
					assertNoErr(t, fmt.Sprintf("%s op[%d] EndBatch", name, nextIdx), m.EndBatch())
				})
				assertNoErr(t, fmt.Sprintf("%s op[%d] invariants after batch", name, i), m.VerifyInvariants())
				assertLogsEqual(t, fmt.Sprintf("%s op[%d] after batch", name, i), modelLog, rxLog)
				i = nextIdx
				continue

			case opEndBatch:
				if batchDepth > 0 {
					return i + 1
				}
				i++
				continue

			case opSetSignal:
				sIdx := op.target % len(mSigs)
				assertNoErr(t, fmt.Sprintf("%s op[%d] SetSignal(%d,%d)", name, i, sIdx, op.val), m.SetSignal(mSigs[sIdx], op.val))
				rSigs[sIdx].Set(op.val)

			case opPeekMemo:
				mIdx := op.target % len(mMemos)
				// Only peek memos whose owner is still alive (see README note on disposed Memo.Get).
				if !m.OwnerDisposed(mOwners[sc.memos[mIdx].owner]) {
					mv, err := m.PeekMemo(mMemos[mIdx])
					assertNoErr(t, fmt.Sprintf("%s op[%d] PeekMemo(%d)", name, i, mIdx), err)
					rv := rMemos[mIdx].Peek()
					want := evalIdealMemo(sc, snapshotModelSigs(), mIdx)
					if mv != rv || mv != want {
						t.Fatalf("%s op[%d] PeekMemo(%d): model=%d rx=%d ideal=%d", name, i, mIdx, mv, rv, want)
					}
				}

			case opDisposeOwner:
				oIdx := op.target % numOwners
				assertNoErr(t, fmt.Sprintf("%s op[%d] DisposeOwner(%d)", name, i, oIdx), m.DisposeOwner(mOwners[oIdx]))
				rOwners[oIdx].Dispose()

			case opAddOwnerCleanup:
				oIdx := op.target % numOwners
				addOwnerCleanup(oIdx)

			case opFlush:
				assertNoErr(t, fmt.Sprintf("%s op[%d] Flush", name, i), m.Flush())
				rx.Flush(ctxRoot)
			}

			assertNoErr(t, fmt.Sprintf("%s op[%d] (%v) VerifyInvariants", name, i, op), m.VerifyInvariants())
			assertLogsEqual(t, fmt.Sprintf("%s op[%d] (%v)", name, i, op), modelLog, rxLog)
			i++
		}
		return len(sc.ops)
	}

	execOps(0, 0)

	// Final cross-check: all alive memos match model == rx == pure mathematical oracle.
	finalSigs := snapshotModelSigs()
	for i := range sc.memos {
		if m.OwnerDisposed(mOwners[sc.memos[i].owner]) {
			if !rOwners[sc.memos[i].owner].Disposed() {
				t.Fatalf("%s: owner %d disposed in model but alive in rx", name, sc.memos[i].owner)
			}
			continue
		}
		mv, err := m.PeekMemo(mMemos[i])
		assertNoErr(t, fmt.Sprintf("%s final PeekMemo(%d)", name, i), err)
		rv := rMemos[i].Peek()
		want := evalIdealMemo(sc, finalSigs, i)
		if mv != rv || mv != want {
			t.Fatalf("%s final PeekMemo(%d): model=%d rx=%d ideal=%d", name, i, mv, rv, want)
		}
	}
	assertNoErr(t, name+" final VerifyInvariants", m.VerifyInvariants())
	assertLogsEqual(t, name+" final trace", modelLog, rxLog)

	// Final teardown: dispose root and verify remaining LIFO cleanup sequence is 100% identical!
	assertNoErr(t, name+" final root DisposeOwner", m.DisposeOwner(mOwners[0]))
	rootR.Dispose()
	assertNoErr(t, name+" post-dispose VerifyInvariants", m.VerifyInvariants())
	assertLogsEqual(t, name+" post-dispose cleanup trace", modelLog, rxLog)
}

// ============================================================================
// 3. Randomized 250-DAG Differential Verification Suite
// ============================================================================

func generateRandomScenario(rng *rand.Rand) *dagScenario {
	numOwners := 3 + rng.Intn(4) // 3..6 owners
	ownerParents := make([]int, numOwners)
	ownerParents[0] = -1
	for i := 1; i < numOwners; i++ {
		ownerParents[i] = rng.Intn(i)
	}

	numSignals := 3 + rng.Intn(3) // 3..5 signals
	initSignals := make([]int, numSignals)
	for i := range initSignals {
		initSignals[i] = rng.Intn(5) - 1 // -1..3
	}

	numMemos := 3 + rng.Intn(4) // 3..6 memos
	memos := make([]memoSpec, numMemos)
	pickDepForOwner := func(owner, maxMemo int) depSpec {
		var validMemos []int
		for j := 0; j < maxMemo; j++ {
			if isAncestorOrEqual(ownerParents, memos[j].owner, owner) {
				validMemos = append(validMemos, j)
			}
		}
		if len(validMemos) > 0 && rng.Intn(10) < 6 {
			return depSpec{isMemo: true, idx: validMemos[rng.Intn(len(validMemos))]}
		}
		return depSpec{isMemo: false, idx: rng.Intn(numSignals)}
	}

	for i := 0; i < numMemos; i++ {
		o := rng.Intn(numOwners)
		// Bias earlier memos toward shallower owners so deeper memos/watches form rich diamonds.
		if i < 2 && rng.Intn(10) < 7 {
			o = 0
		}
		memos[i] = memoSpec{
			owner:      o,
			kind:       memoExprKind(rng.Intn(int(exprKindCount))),
			condSig:    rng.Intn(numSignals),
			depA:       pickDepForOwner(o, i),
			depB:       pickDepForOwner(o, i),
			hasCleanup: rng.Intn(2) == 0,
		}
	}

	numWatches := 3 + rng.Intn(4) // 3..6 watches
	watches := make([]watchSpec, numWatches)
	for i := 0; i < numWatches; i++ {
		o := rng.Intn(numOwners)
		nStatic := 1 + rng.Intn(3)
		staticDeps := make([]depSpec, nStatic)
		for k := 0; k < nStatic; k++ {
			staticDeps[k] = pickDepForOwner(o, numMemos)
		}
		// Optionally allow a watch to dispose a non-ancestor owner mid-flush!
		disposeTarget := -1
		if i == 0 && numOwners > 2 && rng.Intn(3) == 0 {
			var candidates []int
			for cand := 1; cand < numOwners; cand++ {
				if !isAncestorOrEqual(ownerParents, cand, o) {
					candidates = append(candidates, cand)
				}
			}
			if len(candidates) > 0 {
				disposeTarget = candidates[rng.Intn(len(candidates))]
			}
		}
		watches[i] = watchSpec{
			owner:        o,
			condSig:      rng.Intn(numSignals),
			hasBranch:    rng.Intn(2) == 0,
			staticDeps:   staticDeps,
			branchA:      pickDepForOwner(o, numMemos),
			branchB:      pickDepForOwner(o, numMemos),
			cleanups:     rng.Intn(3), // 0..2 Track.OnCleanup hooks
			disposeOwner: disposeTarget,
			triggerSig:   rng.Intn(numSignals),
			triggerVal:   rng.Intn(4),
		}
	}

	initCleanups := make([]int, numOwners+2)
	for i := range initCleanups {
		initCleanups[i] = rng.Intn(numOwners)
	}

	numOps := 25 + rng.Intn(16) // 25..40 ops
	ops := make([]opSpec, numOps)
	for i := 0; i < numOps; i++ {
		roll := rng.Intn(100)
		switch {
		case roll < 48: // SetSignal (frequently exercises equality cutoff & branch flips)
			ops[i] = opSpec{kind: opSetSignal, target: rng.Intn(numSignals), val: rng.Intn(6) - 1}
		case roll < 62: // BeginBatch
			ops[i] = opSpec{kind: opBeginBatch}
		case roll < 74: // EndBatch
			ops[i] = opSpec{kind: opEndBatch}
		case roll < 86: // PeekMemo
			ops[i] = opSpec{kind: opPeekMemo, target: rng.Intn(numMemos)}
		case roll < 92: // DisposeOwner (prefer non-root so graph stays active longer)
			target := 1 + rng.Intn(numOwners-1)
			if i > numOps-5 && rng.Intn(4) == 0 {
				target = 0
			}
			ops[i] = opSpec{kind: opDisposeOwner, target: target}
		case roll < 97: // AddOwnerCleanup (tests both alive and already-disposed owners)
			ops[i] = opSpec{kind: opAddOwnerCleanup, target: rng.Intn(numOwners)}
		default: // Explicit Flush
			ops[i] = opSpec{kind: opFlush}
		}
	}

	return &dagScenario{
		ownerParents: ownerParents,
		initSignals:  initSignals,
		memos:        memos,
		watches:      watches,
		initCleanups: initCleanups,
		ops:          ops,
	}
}

func TestDiffModelVsRealRxRandomized(t *testing.T) {
	const numScenarios = 250
	rng := rand.New(rand.NewSource(0x60FEBF01))
	for i := 0; i < numScenarios; i++ {
		sc := generateRandomScenario(rng)
		runDiffScenario(t, fmt.Sprintf("RandDAG#%03d", i), sc)
	}
}

// ============================================================================
// 4. Native Go Differential Fuzzer (testing.F)
// ============================================================================

type byteDecoder struct {
	data []byte
	pos  int
}

func (d *byteDecoder) next() byte {
	if len(d.data) == 0 {
		return 0
	}
	b := d.data[d.pos%len(d.data)]
	d.pos++
	return b
}

func (d *byteDecoder) intn(n int) int {
	if n <= 1 {
		return 0
	}
	return int(d.next()) % n
}

func decodeScenarioFromBytes(raw []byte) *dagScenario {
	dec := &byteDecoder{data: raw}

	numOwners := 3 + dec.intn(3) // 3..5 owners
	ownerParents := make([]int, numOwners)
	ownerParents[0] = -1
	for i := 1; i < numOwners; i++ {
		ownerParents[i] = dec.intn(i)
	}

	numSignals := 3 + dec.intn(2) // 3..4 signals
	initSignals := make([]int, numSignals)
	for i := range initSignals {
		initSignals[i] = dec.intn(5) - 1
	}

	numMemos := 3 + dec.intn(3) // 3..5 memos
	memos := make([]memoSpec, numMemos)
	pickDep := func(owner, maxMemo int) depSpec {
		var valid []int
		for j := 0; j < maxMemo; j++ {
			if isAncestorOrEqual(ownerParents, memos[j].owner, owner) {
				valid = append(valid, j)
			}
		}
		if len(valid) > 0 && dec.intn(2) == 1 {
			return depSpec{isMemo: true, idx: valid[dec.intn(len(valid))]}
		}
		return depSpec{isMemo: false, idx: dec.intn(numSignals)}
	}

	for i := 0; i < numMemos; i++ {
		o := dec.intn(numOwners)
		if i == 0 {
			o = 0
		}
		memos[i] = memoSpec{
			owner:      o,
			kind:       memoExprKind(dec.intn(int(exprKindCount))),
			condSig:    dec.intn(numSignals),
			depA:       pickDep(o, i),
			depB:       pickDep(o, i),
			hasCleanup: dec.intn(2) == 1,
		}
	}

	numWatches := 3 + dec.intn(3) // 3..5 watches
	watches := make([]watchSpec, numWatches)
	for i := 0; i < numWatches; i++ {
		o := dec.intn(numOwners)
		nStatic := 1 + dec.intn(2)
		staticDeps := make([]depSpec, nStatic)
		for k := 0; k < nStatic; k++ {
			staticDeps[k] = pickDep(o, numMemos)
		}
		disposeTarget := -1
		if i == 0 && dec.intn(4) == 0 {
			var cands []int
			for cand := 1; cand < numOwners; cand++ {
				if !isAncestorOrEqual(ownerParents, cand, o) {
					cands = append(cands, cand)
				}
			}
			if len(cands) > 0 {
				disposeTarget = cands[dec.intn(len(cands))]
			}
		}
		watches[i] = watchSpec{
			owner:        o,
			condSig:      dec.intn(numSignals),
			hasBranch:    dec.intn(2) == 1,
			staticDeps:   staticDeps,
			branchA:      pickDep(o, numMemos),
			branchB:      pickDep(o, numMemos),
			cleanups:     dec.intn(3),
			disposeOwner: disposeTarget,
			triggerSig:   dec.intn(numSignals),
			triggerVal:   dec.intn(4),
		}
	}

	initCleanups := []int{0, dec.intn(numOwners), dec.intn(numOwners)}

	// Remaining bytes (clamped 8..48 ops) drive the arbitrary operation stream.
	numOps := len(raw)
	if numOps < 8 {
		numOps = 8
	}
	if numOps > 48 {
		numOps = 48
	}
	ops := make([]opSpec, numOps)
	for i := 0; i < numOps; i++ {
		code := dec.next()
		arg1 := int(dec.next())
		arg2 := int(dec.next())%6 - 1
		switch code % 16 {
		case 0, 1, 2, 3, 4, 5, 6:
			ops[i] = opSpec{kind: opSetSignal, target: arg1 % numSignals, val: arg2}
		case 7, 8:
			ops[i] = opSpec{kind: opBeginBatch}
		case 9, 10:
			ops[i] = opSpec{kind: opEndBatch}
		case 11, 12:
			ops[i] = opSpec{kind: opPeekMemo, target: arg1 % numMemos}
		case 13:
			target := 1 + (arg1 % (numOwners - 1))
			if code > 240 {
				target = 0
			}
			ops[i] = opSpec{kind: opDisposeOwner, target: target}
		case 14:
			ops[i] = opSpec{kind: opAddOwnerCleanup, target: arg1 % numOwners}
		default:
			ops[i] = opSpec{kind: opFlush}
		}
	}

	return &dagScenario{
		ownerParents: ownerParents,
		initSignals:  initSignals,
		memos:        memos,
		watches:      watches,
		initCleanups: initCleanups,
		ops:          ops,
	}
}

func FuzzRxAgainstFormalModel(f *testing.F) {
	// Seed corpus covering diamonds, nested batches, branch switches, early cutoffs, and disposals.
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19})
	f.Add([]byte{7, 0, 2, 7, 1, 3, 9, 0, 0, 9, 0, 0, 11, 0, 0, 13, 1, 0, 0, 0, 4})
	f.Add([]byte{2, 2, 4, 5, 1, 0, 3, 0, 2, 1, 0, 4, 2, 2, 0, 2, 11, 1, 12, 2, 14, 1, 13, 2})
	f.Add([]byte{255, 128, 64, 32, 16, 8, 4, 2, 1, 0, 13, 2, 14, 2, 0, 1, 3, 7, 0, 2, 9})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 {
			return
		}
		sc := decodeScenarioFromBytes(data)
		runDiffScenario(t, "Fuzz", sc)
	})
}
