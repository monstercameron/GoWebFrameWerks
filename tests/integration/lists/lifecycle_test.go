//go:build !js || !wasm

package lists_test

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

type disposalTracker struct {
	mu          sync.Mutex
	ownerCounts []int
	unmounts    []int
}

func (dt *disposalTracker) newInstance() int {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	id := len(dt.ownerCounts)
	dt.ownerCounts = append(dt.ownerCounts, 0)
	dt.unmounts = append(dt.unmounts, 0)
	return id
}

func (dt *disposalTracker) markOwner(id int) {
	dt.mu.Lock()
	dt.ownerCounts[id]++
	dt.mu.Unlock()
}

func (dt *disposalTracker) markUnmount(id int) {
	dt.mu.Lock()
	dt.unmounts[id]++
	dt.mu.Unlock()
}

func (dt *disposalTracker) assertAllDisposedOnce(t *testing.T, checkUnmount bool) {
	t.Helper()
	dt.mu.Lock()
	defer dt.mu.Unlock()
	if len(dt.ownerCounts) == 0 {
		t.Fatal("no row instances were mounted")
	}
	for id, c := range dt.ownerCounts {
		if c != 1 {
			t.Fatalf("row instance %d owner cleanup count = %d, want 1", id, c)
		}
		if checkUnmount && dt.unmounts[id] != 1 {
			t.Fatalf("row instance %d OnUnmount count = %d, want 1", id, dt.unmounts[id])
		}
	}
}

func TestRowOwnersDisposedOnceOnListMutations(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(6), itemKey)
	var tracker disposalTracker

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Ul(
			h.For(list, func(rowCtx context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				inst := tracker.newInstance()
				if o, ok := rx.OwnerFromContext(rowCtx); ok && o != nil {
					o.OnCleanup(func() { tracker.markOwner(inst) })
				}
				return h.Li(
					h.OnUnmount(func(_ *h.ElRef) { tracker.markUnmount(inst) }),
					h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
				)
			}),
		)
	})

	list.RemoveKey(1)
	dom.Flush()
	list.Append(listItem{ID: 6, Label: "six"}, listItem{ID: 7, Label: "seven"})
	dom.Flush()
	list.Set(0, listItem{ID: 100, Label: "replaced"})
	dom.Flush()
	list.SetAll([]listItem{{ID: 100, Label: "keep"}, {ID: 200, Label: "new"}})
	dom.Flush()
	list.Clear()
	dom.Flush()
	list.SetAll(makeListItems(3))
	dom.Flush()

	// Final unmount disposes the remaining 3 rows.
	dom.Env().AssertNoLeaks()
	tracker.assertAllDisposedOnce(t, true)
}

func TestRowOwnersDisposedOnceDerivedFilterCycles(t *testing.T) {
	src := rx.NewKeyedList(makeListItems(10), itemKey)
	evenOnly := rx.New(false)
	var tracker disposalTracker

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[listItem]{
			Deps: func(tr *rx.Track) { evenOnly.Get(tr) },
			Filter: func(it listItem) bool {
				return !evenOnly.Peek() || it.ID%2 == 0
			},
		})
		return h.Ul(
			h.For(derived, func(rowCtx context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				inst := tracker.newInstance()
				if o, ok := rx.OwnerFromContext(rowCtx); ok && o != nil {
					o.OnCleanup(func() { tracker.markOwner(inst) })
				}
				return h.Li(
					h.OnUnmount(func(_ *h.ElRef) { tracker.markUnmount(inst) }),
					h.T(strconv.Itoa(item.Peek().ID)),
				)
			}),
		)
	})

	for i := 0; i < 5; i++ {
		evenOnly.Set(true)
		dom.Flush()
		evenOnly.Set(false)
		dom.Flush()
	}

	// Expected instances: 10 initial + 5 cycles * 5 re-mounted odd rows = 35.
	if got := len(tracker.ownerCounts); got != 35 {
		t.Fatalf("mounted row instances across 5 cycles = %d, want 35", got)
	}

	dom.Env().AssertNoLeaks()
	tracker.assertAllDisposedOnce(t, true)
}

func TestRowOwnersDisposedOnceVirtualScroll(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(100), itemKey)
	ctrl := virtual.NewScrollController()
	var tracker disposalTracker

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return virtual.List(ctx, list, virtual.Options{
			ItemHeight:     40,
			ViewportHeight: 160,
			Overscan:       2,
			Controller:     ctrl,
		}, func(rowCtx context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			inst := tracker.newInstance()
			if o, ok := rx.OwnerFromContext(rowCtx); ok && o != nil {
				o.OnCleanup(func() { tracker.markOwner(inst) })
			}
			return h.Div(
				h.OnUnmount(func(_ *h.ElRef) { tracker.markUnmount(inst) }),
				h.T(item.Peek().Label),
			)
		})
	})

	for _, offset := range []float64{120, 400, 2000, 3900, 1200, 0} {
		ctrl.ScrollToOffset(offset)
		dom.Flush()
	}

	dom.Env().AssertNoLeaks()
	tracker.assertAllDisposedOnce(t, true)
}

func TestRowOwnersDisposedOnceConditionalToggleAndNestedFor(t *testing.T) {
	type groupRow struct {
		ID       int
		Children *rx.KeyedList[int, listItem]
	}

	show := rx.New(true)
	groups := rx.NewKeyedList([]groupRow{
		{ID: 1, Children: rx.NewKeyedList(makeListItems(3), itemKey)},
		{ID: 2, Children: rx.NewKeyedList(makeListItems(2), itemKey)},
	}, func(g groupRow) int { return g.ID })

	var tracker disposalTracker
	ctrl := virtual.NewScrollController()

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.If(show.Get, func(ctx context.Context) h.Node {
			return h.Div(
				h.For(groups, func(outerCtx context.Context, g rx.Read[groupRow], _ rx.Read[int]) h.Node {
					outerInst := tracker.newInstance()
					if o, ok := rx.OwnerFromContext(outerCtx); ok && o != nil {
						o.OnCleanup(func() { tracker.markOwner(outerInst) })
					}
					return h.Div(
						h.OnUnmount(func(_ *h.ElRef) { tracker.markUnmount(outerInst) }),
						h.For(g.Peek().Children, func(innerCtx context.Context, it rx.Read[listItem], _ rx.Read[int]) h.Node {
							innerInst := tracker.newInstance()
							if o, ok := rx.OwnerFromContext(innerCtx); ok && o != nil {
								o.OnCleanup(func() { tracker.markOwner(innerInst) })
							}
							return h.Span(
								h.OnUnmount(func(_ *h.ElRef) { tracker.markUnmount(innerInst) }),
								h.T(it.Peek().Label),
							)
						}),
					)
				}),
				virtual.List(ctx, groups.RowsSnapshot(rx.Untracked())[0].Item.Peek().Children, virtual.Options{
					ItemHeight:     30,
					ViewportHeight: 90,
					Overscan:       1,
					Controller:     ctrl,
				}, func(vCtx context.Context, it rx.Read[listItem], _ rx.Read[int]) h.Node {
					vInst := tracker.newInstance()
					if o, ok := rx.OwnerFromContext(vCtx); ok && o != nil {
						o.OnCleanup(func() { tracker.markOwner(vInst) })
					}
					return h.Div(
						h.OnUnmount(func(_ *h.ElRef) { tracker.markUnmount(vInst) }),
						h.T(it.Peek().Label),
					)
				}),
			)
		})
	})

	// Remove outer group 2 -> must dispose outer 2 plus its 2 inner rows.
	groups.RemoveKey(2)
	dom.Flush()

	// Toggle condition false -> true -> false.
	show.Set(false)
	dom.Flush()
	show.Set(true)
	dom.Flush()
	show.Set(false)
	dom.Flush()

	dom.Env().AssertNoLeaks()
	tracker.assertAllDisposedOnce(t, true)
}

func TestKeyedListWithAsyncRowCleanupNoGoroutineLeak(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(4), itemKey)
	var started, stopped atomic.Int64
	var wg sync.WaitGroup

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Ul(
			h.For(list, func(rowCtx context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				stop := make(chan struct{})
				done := make(chan struct{})
				wg.Add(1)
				started.Add(1)
				go func() {
					defer wg.Done()
					defer close(done)
					defer stopped.Add(1)
					<-stop
				}()
				if o, ok := rx.OwnerFromContext(rowCtx); ok && o != nil {
					o.OnCleanup(func() {
						close(stop)
						<-done
					})
				}
				return h.Li(h.T(item.Peek().Label))
			}),
		)
	})

	list.RemoveKey(1)
	list.RemoveKey(3)
	dom.Flush()
	if got := stopped.Load(); got != 2 {
		t.Fatalf("stopped goroutines after removing 2 rows = %d, want 2", got)
	}

	dom.Env().AssertNoLeaks()
	wg.Wait()
	if got, want := stopped.Load(), started.Load(); got != want {
		t.Fatalf("stopped goroutines = %d, want %d", got, want)
	}
}
