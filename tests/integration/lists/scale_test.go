//go:build !js || !wasm

package lists_test

import (
	"cmp"
	"context"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

const tenK = 10_000

func TestTenKVirtualListInitialAndScrollOps(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(tenK), itemKey)
	ctrl := virtual.NewScrollController()
	var renderOps, textEvalOps int

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		node := virtual.List(ctx, list, virtual.Options{
			ItemHeight:     40,
			ViewportHeight: 400, // 10 visible
			Overscan:       5,   // <= 20 rows in window
			Controller:     ctrl,
		}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			renderOps++
			return h.Div(
				h.Data("testid", "vrow"),
				h.Data("key", strconv.Itoa(item.Peek().ID)),
				h.BindText(func(tr *rx.Track) string {
					textEvalOps++
					return item.Get(tr).Label
				}),
			)
		})
		return node
	})

	// Initial render: 10 visible + 5 overscan = 15 rows (NOT 10,000).
	if renderOps != 15 {
		t.Fatalf("10k initial renderOps = %d, want 15", renderOps)
	}
	if textEvalOps != 15 {
		t.Fatalf("10k initial textEvalOps = %d, want 15", textEvalOps)
	}
	if got := findCSSVar(t, dom, "--fw-virt-total"); got != "400000px" {
		t.Fatalf("10k --fw-virt-total = %q, want %q", got, "400000px")
	}

	// Scroll down by 5 rows (200px): window shifts from [0:15] to [0:20] -> only 5 new rows mount.
	renderBefore := renderOps
	ctrl.ScrollToOffset(200)
	dom.Flush()
	if got := renderOps - renderBefore; got != 5 {
		t.Fatalf("renderOps for 5-row scroll = %d, want 5", got)
	}

	// Jump to middle (row 5000): window is [4995:5015] -> at most 20 new rows mount.
	renderBefore = renderOps
	ctrl.ScrollToIndex(5000)
	dom.Flush()
	if got := renderOps - renderBefore; got != 20 {
		t.Fatalf("renderOps for jump to row 5000 = %d, want 20", got)
	}

	// Single visible UpdateKey: 0 new row renders, exactly 1 text node re-eval.
	renderBefore = renderOps
	textBefore := textEvalOps
	list.UpdateKey(5000, func(it *listItem) { it.Label = "updated-5000" })
	dom.Flush()
	if got := renderOps - renderBefore; got != 0 {
		t.Fatalf("renderOps on UpdateKey = %d, want 0", got)
	}
	if got := textEvalOps - textBefore; got != 1 {
		t.Fatalf("textEvalOps on UpdateKey = %d, want 1", got)
	}

	// Single off-screen UpdateKey: 0 row renders and 0 text node re-evals.
	renderBefore = renderOps
	textBefore = textEvalOps
	list.UpdateKey(100, func(it *listItem) { it.Label = "offscreen" })
	dom.Flush()
	if got := renderOps - renderBefore; got != 0 {
		t.Fatalf("renderOps on off-screen UpdateKey = %d, want 0", got)
	}
	if got := textEvalOps - textBefore; got != 0 {
		t.Fatalf("textEvalOps on off-screen UpdateKey = %d, want 0", got)
	}

	dom.Env().AssertNoLeaks()
}

func TestTenKVirtualListVariableHeightScanOps(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(tenK), itemKey)
	ctrl := virtual.NewScrollController()
	heightCalls := 0

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return virtual.List(ctx, list, virtual.Options{
			ItemHeight:     40,
			ViewportHeight: 400,
			Overscan:       5,
			Controller:     ctrl,
			ItemHeightFn: func(index int) float64 {
				heightCalls++
				if index%3 == 0 {
					return 60
				}
				return 30
			},
		}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			return h.Div(h.Data("testid", "vrow"), h.T(item.Peek().Label))
		})
	})

	if heightCalls != tenK {
		t.Fatalf("initial ItemHeightFn calls = %d, want %d", heightCalls, tenK)
	}

	// 50 scroll ticks and an in-place row mutation must perform 0 offset re-scans.
	for i := 1; i <= 50; i++ {
		ctrl.ScrollToOffset(float64(i * 5000))
		dom.Flush()
	}
	list.UpdateKey(500, func(it *listItem) { it.Label = "changed" })
	dom.Flush()
	if heightCalls != tenK {
		t.Fatalf("ItemHeightFn calls after 50 scrolls + UpdateKey = %d, want %d", heightCalls, tenK)
	}

	dom.Env().AssertNoLeaks()
}

func TestTenKDerivedListIncrementalOps(t *testing.T) {
	src := rx.NewKeyedList(makeListItems(tenK), itemKey)
	var stats []rx.RebuildStats
	var renderOps int
	ctrl := virtual.NewScrollController()

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[listItem]{
			Filter:    func(it listItem) bool { return it.Score%2 == 0 },
			Compare:   func(a, b listItem) int { return cmp.Compare(a.Score, b.Score) },
			OnRebuild: func(st rx.RebuildStats) { stats = append(stats, st) },
		})
		return virtual.List(ctx, derived, virtual.Options{
			ItemHeight:     40,
			ViewportHeight: 200, // 5 visible
			Overscan:       2,   // window <= 9 rows
			Controller:     ctrl,
		}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			renderOps++
			return h.Div(
				h.Data("testid", "vrow"),
				h.Data("key", strconv.Itoa(item.Peek().ID)),
				h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
			)
		})
	})

	if len(stats) != 1 || stats[0].Incremental {
		t.Fatalf("initial stats = %+v, want single full build", stats)
	}
	if renderOps != 7 {
		t.Fatalf("initial renderOps = %d, want 7", renderOps)
	}

	// Single UpdateKey, Append, and RemoveKey must all use incremental path (not 10k rebuild).
	renderBefore := renderOps
	src.UpdateKey(5000, func(it *listItem) { it.Label = "edited-5000" })
	dom.Flush()
	if got := stats[len(stats)-1]; !got.Incremental {
		t.Fatalf("UpdateKey on 10k derived list rebuilt fully: %+v", got)
	}
	if got := renderOps - renderBefore; got != 0 {
		t.Fatalf("off-screen derived UpdateKey renderOps = %d, want 0", got)
	}

	src.Append(listItem{ID: tenK + 1, Label: "new-even", Score: tenK + 2})
	dom.Flush()
	if got := stats[len(stats)-1]; !got.Incremental {
		t.Fatalf("Append on 10k derived list rebuilt fully: %+v", got)
	}

	src.RemoveKey(5002)
	dom.Flush()
	if got := stats[len(stats)-1]; !got.Incremental {
		t.Fatalf("RemoveKey on 10k derived list rebuilt fully: %+v", got)
	}

	dom.Env().AssertNoLeaks()
}

func TestTenKBatchMutationsOneCommit(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(tenK), itemKey)
	renderOps := 0
	forNode, rowsCalls, reorders := wrapForCounter(h.For(list, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
		renderOps++
		return h.Div(h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }))
	}))

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Div(forNode)
	})

	if renderOps != tenK {
		t.Fatalf("initial 10k renderOps = %d, want %d", renderOps, tenK)
	}
	baseRows, baseReorders, baseRenders := *rowsCalls, *reorders, renderOps

	rx.Batch(dom.Env().Ctx(), func() {
		for i := 0; i < 50; i++ {
			list.UpdateKey(i*100, func(it *listItem) { it.Label = "b-" + strconv.Itoa(i) })
		}
		for i := 0; i < 25; i++ {
			list.Swap(i, tenK-1-i)
		}
		for i := 0; i < 25; i++ {
			list.MoveKey(i*10+1, i*10+5)
		}
	})
	dom.Flush()

	if got := *rowsCalls - baseRows; got != 1 {
		t.Fatalf("10k batch Rows calls = %d, want 1", got)
	}
	if got := *reorders - baseReorders; got != 1 {
		t.Fatalf("10k batch BeforeReorder calls = %d, want 1", got)
	}
	if got := renderOps - baseRenders; got != 0 {
		t.Fatalf("10k batch remounted rows = %d, want 0", got)
	}

	dom.Env().AssertNoLeaks()
}
