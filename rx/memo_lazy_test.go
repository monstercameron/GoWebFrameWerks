package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestMemoLazyPushPullDoesNotRunUnread(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	src := rx.New(0)
	var m1Runs, m2Runs, m3Runs int

	m1 := rx.NewMemo(ctx, func(tr *rx.Track) int {
		m1Runs++
		return src.Get(tr) + 1
	})
	m2 := rx.NewMemo(ctx, func(tr *rx.Track) int {
		m2Runs++
		return m1.Get(tr) * 2
	})
	m3 := rx.NewMemo(ctx, func(tr *rx.Track) int {
		m3Runs++
		return m2.Get(tr) + 10
	})

	// Creation alone must never eagerly evaluate any Memo.
	if m1Runs != 0 || m2Runs != 0 || m3Runs != 0 {
		t.Fatalf("expected 0 eager runs on creation, got m1=%d m2=%d m3=%d", m1Runs, m2Runs, m3Runs)
	}

	// Mutating upstream 1000x before any read must run unread memos 0 times.
	for i := 1; i <= 1000; i++ {
		src.Set(i)
	}
	if m1Runs != 0 || m2Runs != 0 || m3Runs != 0 {
		t.Fatalf("expected 0 runs while unread before first pull, got m1=%d m2=%d m3=%d", m1Runs, m2Runs, m3Runs)
	}

	// Reading once pulls the chain lazily: each memo runs exactly once.
	got := m3.Get(rx.Untracked())
	want := (1000+1)*2 + 10
	if got != want {
		t.Fatalf("m3.Get() = %d, want %d", got, want)
	}
	if m1Runs != 1 || m2Runs != 1 || m3Runs != 1 {
		t.Fatalf("expected 1 run each after initial pull, got m1=%d m2=%d m3=%d", m1Runs, m2Runs, m3Runs)
	}

	// Repeated reads while clean must hit cache (0 additional evaluations).
	for i := 0; i < 10; i++ {
		if v := m3.Get(rx.Untracked()); v != want {
			t.Fatalf("cached m3.Get() = %d, want %d", v, want)
		}
	}
	if m1Runs != 1 || m2Runs != 1 || m3Runs != 1 {
		t.Fatalf("expected cached reads to run 0 times, got m1=%d m2=%d m3=%d", m1Runs, m2Runs, m3Runs)
	}

	// Now that the chain is subscribed to src, mutating upstream 1000x while unread
	// must only mark dirty flags (stateDirty / stateCheck) and NEVER execute fn.
	for i := 1001; i <= 2000; i++ {
		src.Set(i)
	}
	if m1Runs != 1 || m2Runs != 1 || m3Runs != 1 {
		t.Fatalf("expected 0 runs during 1000 unread mutations, got m1=%d m2=%d m3=%d", m1Runs, m2Runs, m3Runs)
	}

	// Reading once after 1000 mutations runs each memo exactly 1 additional time.
	got = m3.Get(rx.Untracked())
	want = (2000+1)*2 + 10
	if got != want {
		t.Fatalf("m3.Get() after 1000 mutations = %d, want %d", got, want)
	}
	if m1Runs != 2 || m2Runs != 2 || m3Runs != 2 {
		t.Fatalf("expected 2 total runs each after second pull, got m1=%d m2=%d m3=%d", m1Runs, m2Runs, m3Runs)
	}
}

func TestMemoDiamondGlitchFreeAndShortCircuit(t *testing.T) {
	t.Parallel()

	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	// Diamond: A -> B (A % 2), C (A < 100) -> D (B, C) -> WatchSync
	a := rx.New(2)
	var bRuns, cRuns, dRuns, watchRuns int
	var lastWatched int

	b := rx.NewMemo(ctx, func(tr *rx.Track) int {
		bRuns++
		return a.Get(tr) % 2
	})
	c := rx.NewMemo(ctx, func(tr *rx.Track) bool {
		cRuns++
		return a.Get(tr) < 100
	})
	d := rx.NewMemo(ctx, func(tr *rx.Track) int {
		dRuns++
		bv := b.Get(tr)
		cv := c.Get(tr)
		if cv {
			return bv + 10
		}
		return bv + 20
	})

	rx.WatchSync(ctx, func(tr *rx.Track) {
		watchRuns++
		lastWatched = d.Get(tr)
	})

	if bRuns != 1 || cRuns != 1 || dRuns != 1 || watchRuns != 1 || lastWatched != 10 {
		t.Fatalf("initial state: b=%d c=%d d=%d watch=%d val=%d", bRuns, cRuns, dRuns, watchRuns, lastWatched)
	}

	// Mutate A from 2 -> 4: both B (0 == 0) and C (true == true) return unchanged values.
	// D and WatchSync MUST short-circuit via stateCheck and run 0 extra times!
	a.Set(4)
	if bRuns != 2 || cRuns != 2 {
		t.Fatalf("expected B and C to re-check once, got b=%d c=%d", bRuns, cRuns)
	}
	if dRuns != 1 || watchRuns != 1 {
		t.Fatalf("expected D and WatchSync to short-circuit (0 extra runs), got d=%d watch=%d", dRuns, watchRuns)
	}

	// Mutate A from 4 -> 6 -> 8 -> 10: still same parity and < 100.
	for _, next := range []int{6, 8, 10} {
		a.Set(next)
	}
	if dRuns != 1 || watchRuns != 1 {
		t.Fatalf("expected D and WatchSync to remain at 1 run, got d=%d watch=%d", dRuns, watchRuns)
	}

	// Mutate A from 10 -> 101: BOTH B (0 -> 1) and C (true -> false) change simultaneously.
	// D must see the consistent pair (1, false) -> 21 in a single glitch-free run!
	var observed []int
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, d.Get(tr))
	})
	observed = observed[:0]

	a.Set(101)
	if dRuns != 2 || watchRuns != 2 || lastWatched != 21 {
		t.Fatalf("after 10->101: d=%d watch=%d val=%d (want d=2 watch=2 val=21)", dRuns, watchRuns, lastWatched)
	}
	if len(observed) != 1 || observed[0] != 21 {
		t.Fatalf("glitch detected in diamond: observed=%v, want [21]", observed)
	}

	// Mutate A from 101 -> 103: B (1 == 1) and C (false == false) unchanged -> D runs 0 extra times.
	a.Set(103)
	if dRuns != 2 || watchRuns != 2 {
		t.Fatalf("expected short-circuit on 101->103, got d=%d watch=%d", dRuns, watchRuns)
	}

	// Also verify pure pull-mode diamond (no WatchSync) short-circuits D when pulled directly.
	pSrc := rx.New(10)
	var pBRuns, pCRuns, pDRuns int
	pB := rx.NewMemo(ctx, func(tr *rx.Track) int {
		pBRuns++
		return pSrc.Get(tr) / 10
	})
	pC := rx.NewMemo(ctx, func(tr *rx.Track) bool {
		pCRuns++
		return pSrc.Get(tr) >= 10
	})
	pD := rx.NewMemo(ctx, func(tr *rx.Track) int {
		pDRuns++
		v := pB.Get(tr)
		if pC.Get(tr) {
			return v + 100
		}
		return v
	})
	if got := pD.Get(rx.Untracked()); got != 101 || pDRuns != 1 {
		t.Fatalf("initial pull diamond: got=%d pDRuns=%d", got, pDRuns)
	}
	pSrc.Set(15) // pB=1 (unchanged), pC=true (unchanged)
	if got := pD.Get(rx.Untracked()); got != 101 {
		t.Fatalf("after pSrc=15: got=%d, want 101", got)
	}
	if pBRuns != 2 || pCRuns != 2 || pDRuns != 1 {
		t.Fatalf("pull diamond short-circuit failed: pB=%d pC=%d pD=%d (want 2, 2, 1)", pBRuns, pCRuns, pDRuns)
	}
}

func BenchmarkMemoLazyDirtyPropagation(b *testing.B) {
	for _, depth := range []int{1, 16, 64} {
		name := "depth=1"
		if depth == 16 {
			name = "depth=16"
		} else if depth == 64 {
			name = "depth=64"
		}
		b.Run(name, func(b *testing.B) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			src := rx.New(0)
			var evals int
			cur := rx.NewMemo(ctx, func(tr *rx.Track) int {
				evals++
				return src.Get(tr) + 1
			})
			for i := 1; i < depth; i++ {
				prev := cur
				cur = rx.NewMemo(ctx, func(tr *rx.Track) int {
					evals++
					return prev.Get(tr) + 1
				})
			}

			// Pull once to establish subscriptions across the entire chain.
			_ = cur.Get(rx.Untracked())
			if evals != depth {
				b.Fatalf("setup evals=%d, want %d", evals, depth)
			}

			b.ReportAllocs()
			b.ResetTimer()
			for i := 1; i <= b.N; i++ {
				src.Set(i)
			}
			b.StopTimer()

			if evals != depth {
				b.Fatalf("unread memo chain evaluated during dirty propagation: evals=%d, want %d", evals, depth)
			}
		})
	}
}
