package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type allocStoreRecord struct {
	A int
	B int
	C string
	D int
}

type allocListItem struct {
	ID    int
	Value int
}

var (
	allocStoreLensA = rx.NewLens(
		func(r allocStoreRecord) int { return r.A },
		func(r *allocStoreRecord, v int) { r.A = v },
	)
	allocStoreLensB = rx.NewLens(
		func(r allocStoreRecord) int { return r.B },
		func(r *allocStoreRecord, v int) { r.B = v },
	)
)

var (
	allocIntSink  int
	allocBoolSink bool
)

func allocExpect(dev, prod float64) float64 {
	if isProductionBuild {
		return prod
	}
	return dev
}

// TestWave2AllocCeilings verifies exact allocation counts (testing.AllocsPerRun)
// for rx hot paths so accidental regressions are caught immediately.
func TestWave2AllocCeilings(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	t.Cleanup(func() { assertNoGoroutineLeaks(t) })

	cases := []struct {
		name string
		runs int
		want func() float64
		fn   func(t *testing.T) func()
	}{
		{
			name: "Signal.Get untracked",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=0, prod=0
			want: func() float64 { return allocExpect(0, 0) },
			fn: func(t *testing.T) func() {
				sig := rx.New(42)
				tr := rx.Untracked()
				return func() {
					allocIntSink = sig.Get(tr)
				}
			},
		},
		{
			name: "Signal.Peek",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=0, prod=0
			want: func() float64 { return allocExpect(0, 0) },
			fn: func(t *testing.T) func() {
				sig := rx.New(42)
				return func() {
					allocIntSink = sig.Peek()
				}
			},
		},
		{
			name: "Signal.Get tracked existing dep",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=1, prod=0.
			// dev alloc is &Track{} in runCompLocked; prod reuses c.inlineTrack.
			want: func() float64 { return allocExpect(1, 0) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				trigger := rx.New(0)
				dep := rx.New(7)
				rx.WatchSync(ctx, func(tr *rx.Track) {
					_ = trigger.Get(tr)
					allocIntSink = dep.Get(tr)
				})
				n := 0
				return func() {
					n++
					trigger.Set(n)
				}
			},
		},
		{
			name: "Signal.Set 0 subscribers",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=0, prod=0.
			want: func() float64 { return allocExpect(0, 0) },
			fn: func(t *testing.T) func() {
				sig := rx.New(0)
				n := 0
				return func() {
					n++
					sig.Set(n)
				}
			},
		},
		{
			name: "Signal.Set 1 subscriber",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=1, prod=0.
			// dev alloc is &Track{} in runCompLocked; prod reuses c.inlineTrack.
			want: func() float64 { return allocExpect(1, 0) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				sig := rx.New(0)
				rx.WatchSync(ctx, func(tr *rx.Track) {
					allocIntSink = sig.Get(tr)
				})
				n := 0
				return func() {
					n++
					sig.Set(n)
				}
			},
		},
		{
			name: "Signal.Set 100 subscribers",
			runs: 50,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=104, prod=4.
			// prod: 4 slice-growth allocs past stackSubs [8]*compNode (16,32,64,128).
			// dev: +100 &Track{} allocs in runCompLocked.
			want: func() float64 { return allocExpect(104, 4) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				sig := rx.New(0)
				for range 100 {
					rx.WatchSync(ctx, func(tr *rx.Track) {
						allocIntSink = sig.Get(tr)
					})
				}
				n := 0
				return func() {
					n++
					sig.Set(n)
				}
			},
		},
		{
			name: "Memo.Get clean",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=0, prod=0.
			want: func() float64 { return allocExpect(0, 0) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				sig := rx.New(5)
				m := rx.NewMemo(ctx, func(tr *rx.Track) int {
					return sig.Get(tr) * 2
				})
				tr := rx.Untracked()
				_ = m.Get(tr)
				return func() {
					allocIntSink = m.Get(tr)
				}
			},
		},
		{
			name: "Memo.Get dirty",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=3, prod=2.
			// dev adds +1 &Track{} in Memo.evaluate; prod reuses m.comp.inlineTrack.
			want: func() float64 { return allocExpect(3, 2) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				sig := rx.New(0)
				m := rx.NewMemo(ctx, func(tr *rx.Track) int {
					return sig.Get(tr) * 2
				})
				tr := rx.Untracked()
				_ = m.Get(tr)
				n := 0
				return func() {
					n++
					sig.Set(n)
					allocIntSink = m.Get(tr)
				}
			},
		},
		{
			name: "Batch of 10 sets with 1 subscriber",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=1, prod=0.
			want: func() float64 { return allocExpect(1, 0) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				sig := rx.New(0)
				rx.WatchSync(ctx, func(tr *rx.Track) {
					allocIntSink = sig.Get(tr)
				})
				n := 0
				batchFn := func() {
					for range 10 {
						n++
						sig.Set(n)
					}
				}
				return func() {
					rx.Batch(ctx, batchFn)
				}
			},
		},
		{
			name: "Batch of 100 sets with 1 subscriber",
			runs: 50,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=1, prod=0.
			want: func() float64 { return allocExpect(1, 0) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				sig := rx.New(0)
				rx.WatchSync(ctx, func(tr *rx.Track) {
					allocIntSink = sig.Get(tr)
				})
				n := 0
				batchFn := func() {
					for range 100 {
						n++
						sig.Set(n)
					}
				}
				return func() {
					rx.Batch(ctx, batchFn)
				}
			},
		},
		{
			name: "Effect re-run",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=2, prod=1. Go 1.25.0 linux/windows: 1 (dev),
			// so the check is a ceiling.
			// prod: 1 fresh child *Owner per run; dev: +1 &Track{}.
			want: func() float64 { return allocExpect(2, 1) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				sig := rx.New(0)
				rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
					allocIntSink = sig.Get(tr)
				})
				n := 0
				return func() {
					n++
					sig.Set(n)
				}
			},
		},
		{
			name: "Owner child create and dispose",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=1, prod=1.
			want: func() float64 { return allocExpect(1, 1) },
			fn: func(t *testing.T) func() {
				_, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				return func() {
					child := root.NewChild()
					child.Dispose()
				}
			},
		},
		{
			name: "Owner root create and dispose",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=2, prod=2.
			// &Runtime{} + &Owner{} (inlineCtx avoids ownerContext alloc).
			want: func() float64 { return allocExpect(2, 2) },
			fn: func(t *testing.T) func() {
				bg := context.Background()
				return func() {
					_, root := rx.NewRootContext(bg)
					root.Dispose()
				}
			},
		},
		{
			name: "KeyedList Append+RemoveKey steady state",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=1, prod=1.
			// 1 backing []keyedRow slice alloc in Append; 0 in RemoveKey.
			want: func() float64 { return allocExpect(1, 1) },
			fn: func(t *testing.T) func() {
				init := make([]allocListItem, 100)
				for i := range init {
					init[i] = allocListItem{ID: i, Value: i}
				}
				list := rx.NewKeyedList(init, func(it allocListItem) int { return it.ID })
				nextID := 100
				return func() {
					id := nextID
					nextID++
					list.Append(allocListItem{ID: id, Value: id})
					list.RemoveKey(id)
				}
			},
		},
		{
			name: "KeyedList InsertAt middle",
			runs: 50,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=1, prod=1.
			// 1 &keyedRow{} alloc in InsertAt; 0 in RemoveKey.
			want: func() float64 { return allocExpect(1, 1) },
			fn: func(t *testing.T) func() {
				init := make([]allocListItem, 100)
				for i := range init {
					init[i] = allocListItem{ID: i, Value: i}
				}
				list := rx.NewKeyedList(init, func(it allocListItem) int { return it.ID })
				nextID := 100
				return func() {
					id := nextID
					nextID++
					list.InsertAt(50, allocListItem{ID: id, Value: id})
					list.RemoveKey(id)
				}
			},
		},
		{
			name: "KeyedList MoveKey",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=0, prod=0.
			// Toggles key 10 between index 10 and index 90 on every iteration.
			want: func() float64 { return allocExpect(0, 0) },
			fn: func(t *testing.T) func() {
				init := make([]allocListItem, 100)
				for i := range init {
					init[i] = allocListItem{ID: i, Value: i}
				}
				list := rx.NewKeyedList(init, func(it allocListItem) int { return it.ID })
				toggle := false
				return func() {
					toggle = !toggle
					if toggle {
						list.MoveKey(10, 90)
					} else {
						list.MoveKey(10, 10)
					}
				}
			},
		},
		{
			name: "KeyedList MoveKey with index watcher",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=2, prod=1.
			// prod: 1 indexSyncs slice alloc; dev: +1 &Track{} on watcher re-run.
			want: func() float64 { return allocExpect(2, 1) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				init := make([]allocListItem, 100)
				for i := range init {
					init[i] = allocListItem{ID: i, Value: i}
				}
				list := rx.NewKeyedList(init, func(it allocListItem) int { return it.ID })
				rx.WatchSync(ctx, func(tr *rx.Track) {
					allocIntSink = list.IndexOf(tr, 10)
				})
				toggle := false
				return func() {
					toggle = !toggle
					if toggle {
						list.MoveKey(10, 90)
					} else {
						list.MoveKey(10, 10)
					}
				}
			},
		},
		{
			name: "Selector switch 100 keys",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=3, prod=0.
			// dev: 3 &Track{} (selector internal WatchSync + prev key + next key).
			want: func() float64 { return allocExpect(3, 0) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				active := rx.New(0)
				sel := rx.NewSelector(ctx, active.Get)
				for k := range 100 {
					key := k
					rx.WatchSync(ctx, func(tr *rx.Track) {
						allocBoolSink = sel.IsSelected(tr, key)
					})
				}
				n := 0
				return func() {
					n = (n + 1) % 100
					active.Set(n)
				}
			},
		},
		{
			name: "Store FieldSignal.Set",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=4, prod=3.
			// dev adds +1 &Track{} for the field watcher re-run.
			want: func() float64 { return allocExpect(4, 3) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				store := rx.NewStore(allocStoreRecord{A: 1, B: 2, C: "x", D: 4})
				fa := rx.FieldScoped(ctx, store, allocStoreLensA)
				fb := rx.FieldScoped(ctx, store, allocStoreLensB)
				rx.WatchSync(ctx, func(tr *rx.Track) {
					allocIntSink = fa.Get(tr)
				})
				rx.WatchSync(ctx, func(tr *rx.Track) {
					allocIntSink = fb.Get(tr)
				})
				n := 1
				return func() {
					n++
					fa.Set(n)
				}
			},
		},
		{
			name: "Store FieldSignal.Update",
			runs: 100,
			// Measured 2026-12-18 (go1.27.3 windows/arm64): dev=4, prod=3.
			// dev adds +1 &Track{} for the field watcher re-run.
			want: func() float64 { return allocExpect(4, 3) },
			fn: func(t *testing.T) func() {
				ctx, root := rx.NewRootContext(context.Background())
				t.Cleanup(root.Dispose)
				store := rx.NewStore(allocStoreRecord{A: 1, B: 2, C: "x", D: 4})
				fa := rx.FieldScoped(ctx, store, allocStoreLensA)
				rx.WatchSync(ctx, func(tr *rx.Track) {
					allocIntSink = fa.Get(tr)
				})
				inc := func(v int) int { return v + 1 }
				return func() {
					fa.Update(inc)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := tc.fn(t)
			got := testing.AllocsPerRun(tc.runs, run)
			want := tc.want() + allocFwdevExtra(tc.name)
			t.Logf("measured allocs/op = %.1f (want %.1f, prod=%v)", got, want, isProductionBuild)
			// Ceiling, not equality: Go 1.25.0 (the go.mod floor) measures fewer allocations
			// than the Go 1.27.3 calibration for some cases (see want comments).
			if got > want {
				t.Fatalf("allocs/op: got %.1f, want <= %.1f", got, want)
			}
		})
	}
}

func BenchmarkWave2SignalGetUntracked(b *testing.B) {
	b.ReportAllocs()
	sig := rx.New(42)
	tr := rx.Untracked()
	for b.Loop() {
		allocIntSink = sig.Get(tr)
	}
}

func BenchmarkWave2SignalPeek(b *testing.B) {
	b.ReportAllocs()
	sig := rx.New(42)
	for b.Loop() {
		allocIntSink = sig.Peek()
	}
}

func BenchmarkWave2SignalGetTracked(b *testing.B) {
	b.ReportAllocs()
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	trigger := rx.New(0)
	dep := rx.New(7)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = trigger.Get(tr)
		allocIntSink = dep.Get(tr)
	})
	n := 0
	for b.Loop() {
		n++
		trigger.Set(n)
	}
}

func BenchmarkWave2SignalSet(b *testing.B) {
	for _, sub := range []struct {
		name  string
		count int
	}{
		{"0subs", 0},
		{"1sub", 1},
		{"100subs", 100},
	} {
		b.Run(sub.name, func(b *testing.B) {
			b.ReportAllocs()
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()
			sig := rx.New(0)
			for range sub.count {
				rx.WatchSync(ctx, func(tr *rx.Track) {
					allocIntSink = sig.Get(tr)
				})
			}
			n := 0
			for b.Loop() {
				n++
				sig.Set(n)
			}
		})
	}
}

func BenchmarkWave2MemoRead(b *testing.B) {
	b.Run("clean", func(b *testing.B) {
		b.ReportAllocs()
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		sig := rx.New(5)
		m := rx.NewMemo(ctx, func(tr *rx.Track) int {
			return sig.Get(tr) * 2
		})
		tr := rx.Untracked()
		_ = m.Get(tr)
		for b.Loop() {
			allocIntSink = m.Get(tr)
		}
	})

	b.Run("dirty", func(b *testing.B) {
		b.ReportAllocs()
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		sig := rx.New(0)
		m := rx.NewMemo(ctx, func(tr *rx.Track) int {
			return sig.Get(tr) * 2
		})
		tr := rx.Untracked()
		_ = m.Get(tr)
		n := 0
		for b.Loop() {
			n++
			sig.Set(n)
			allocIntSink = m.Get(tr)
		}
	})
}

func BenchmarkWave2BatchSets(b *testing.B) {
	for _, tc := range []struct {
		name string
		sets int
	}{
		{"N10", 10},
		{"N100", 100},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()
			sig := rx.New(0)
			rx.WatchSync(ctx, func(tr *rx.Track) {
				allocIntSink = sig.Get(tr)
			})
			n := 0
			fn := func() {
				for range tc.sets {
					n++
					sig.Set(n)
				}
			}
			for b.Loop() {
				rx.Batch(ctx, fn)
			}
		})
	}
}

func BenchmarkWave2EffectRerun(b *testing.B) {
	b.ReportAllocs()
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	sig := rx.New(0)
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		allocIntSink = sig.Get(tr)
	})
	n := 0
	for b.Loop() {
		n++
		sig.Set(n)
	}
}

func BenchmarkWave2OwnerCreateDispose(b *testing.B) {
	b.Run("child", func(b *testing.B) {
		b.ReportAllocs()
		_, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		for b.Loop() {
			child := root.NewChild()
			child.Dispose()
		}
	})

	b.Run("root", func(b *testing.B) {
		b.ReportAllocs()
		bg := context.Background()
		for b.Loop() {
			_, root := rx.NewRootContext(bg)
			root.Dispose()
		}
	})
}

func BenchmarkWave2KeyedListMutations(b *testing.B) {
	makeList := func() *rx.KeyedList[int, allocListItem] {
		init := make([]allocListItem, 100)
		for i := range init {
			init[i] = allocListItem{ID: i, Value: i}
		}
		return rx.NewKeyedList(init, func(it allocListItem) int { return it.ID })
	}

	b.Run("insert_remove_append", func(b *testing.B) {
		b.ReportAllocs()
		list := makeList()
		nextID := 100
		for b.Loop() {
			id := nextID
			nextID++
			list.Append(allocListItem{ID: id, Value: id})
			list.RemoveKey(id)
		}
	})

	b.Run("insert_remove_middle", func(b *testing.B) {
		b.ReportAllocs()
		list := makeList()
		nextID := 100
		for b.Loop() {
			id := nextID
			nextID++
			list.InsertAt(50, allocListItem{ID: id, Value: id})
			list.RemoveKey(id)
		}
	})

	b.Run("move", func(b *testing.B) {
		b.ReportAllocs()
		list := makeList()
		toggle := false
		for b.Loop() {
			toggle = !toggle
			if toggle {
				list.MoveKey(10, 90)
			} else {
				list.MoveKey(10, 10)
			}
		}
	})

	b.Run("move_with_index_watcher", func(b *testing.B) {
		b.ReportAllocs()
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		list := makeList()
		rx.WatchSync(ctx, func(tr *rx.Track) {
			allocIntSink = list.IndexOf(tr, 10)
		})
		toggle := false
		for b.Loop() {
			toggle = !toggle
			if toggle {
				list.MoveKey(10, 90)
			} else {
				list.MoveKey(10, 10)
			}
		}
	})
}

func BenchmarkWave2SelectorSwitch(b *testing.B) {
	b.ReportAllocs()
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	active := rx.New(0)
	sel := rx.NewSelector(ctx, active.Get)
	for k := range 100 {
		key := k
		rx.WatchSync(ctx, func(tr *rx.Track) {
			allocBoolSink = sel.IsSelected(tr, key)
		})
	}
	n := 0
	for b.Loop() {
		n = (n + 1) % 100
		active.Set(n)
	}
}

func BenchmarkWave2StoreFieldUpdate(b *testing.B) {
	b.Run("Set", func(b *testing.B) {
		b.ReportAllocs()
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		store := rx.NewStore(allocStoreRecord{A: 1, B: 2, C: "x", D: 4})
		fa := rx.FieldScoped(ctx, store, allocStoreLensA)
		fb := rx.FieldScoped(ctx, store, allocStoreLensB)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			allocIntSink = fa.Get(tr)
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			allocIntSink = fb.Get(tr)
		})
		n := 1
		for b.Loop() {
			n++
			fa.Set(n)
		}
	})

	b.Run("Update", func(b *testing.B) {
		b.ReportAllocs()
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		store := rx.NewStore(allocStoreRecord{A: 1, B: 2, C: "x", D: 4})
		fa := rx.FieldScoped(ctx, store, allocStoreLensA)
		rx.WatchSync(ctx, func(tr *rx.Track) {
			allocIntSink = fa.Get(tr)
		})
		inc := func(v int) int { return v + 1 }
		for b.Loop() {
			fa.Update(inc)
		}
	})
}
