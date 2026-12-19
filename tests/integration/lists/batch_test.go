//go:build !js || !wasm

package lists_test

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

func wrapForCounter(node h.Node) (*view.ForNode, *int, *int) {
	forNode := node.(*view.ForNode)
	rowsCalls := new(int)
	reorders := new(int)
	origRows := forNode.Rows
	forNode.Rows = func(tok view.TrackToken) []view.ForRow {
		*rowsCalls++
		return origRows(tok)
	}
	origBefore := forNode.BeforeReorder
	forNode.BeforeReorder = func() {
		*reorders++
		if origBefore != nil {
			origBefore()
		}
	}
	return forNode, rowsCalls, reorders
}

func findForNode(t *testing.T, node h.Node) *view.ForNode {
	t.Helper()
	var walk func(item view.Item) *view.ForNode
	walk = func(item view.Item) *view.ForNode {
		switch n := item.(type) {
		case *view.ForNode:
			return n
		case *view.ElementNode:
			for _, it := range n.Items {
				if found := walk(it); found != nil {
					return found
				}
			}
		case *view.FragmentNode:
			for _, it := range n.Items {
				if found := walk(it); found != nil {
					return found
				}
			}
		}
		return nil
	}
	found := walk(node)
	if found == nil {
		t.Fatal("ForNode not found in tree")
	}
	return found
}

func TestBatchProducesOneDOMCommit(t *testing.T) {
	t.Run("multiple KeyedList mutations in rx.Batch", func(t *testing.T) {
		list := rx.NewKeyedList([]listItem{
			{ID: 1, Label: "a"},
			{ID: 2, Label: "b"},
			{ID: 3, Label: "c"},
		}, itemKey)

		forNode, rowsCalls, reorders := wrapForCounter(h.For(list, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			return h.Li(
				h.Data("key", strconv.Itoa(item.Peek().ID)),
				h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
			)
		}))

		dom := testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Ul(forNode)
		})
		baseRows, baseReorders := *rowsCalls, *reorders

		rx.Batch(dom.Env().Ctx(), func() {
			list.Append(listItem{ID: 4, Label: "d"})
			list.Prepend(listItem{ID: 0, Label: "z"})
			list.RemoveKey(2)
			list.MoveKey(4, 1)
			list.UpdateKey(1, func(it *listItem) { it.Label = "a-updated" })
		})
		dom.Flush()

		if got := *rowsCalls - baseRows; got != 1 {
			t.Fatalf("ForNode.Rows calls in batch = %d, want 1", got)
		}
		if got := *reorders - baseReorders; got != 1 {
			t.Fatalf("BeforeReorder commits in batch = %d, want 1", got)
		}

		els := dom.QueryAll("li")
		gotKeys := make([]string, len(els))
		for i, el := range els {
			gotKeys[i], _ = el.Attr("data-key")
		}
		if want := []string{"0", "4", "1", "3"}; !slices.Equal(gotKeys, want) {
			t.Fatalf("final keys = %v, want %v", gotKeys, want)
		}
		if got := els[2].Text(); got != "a-updated" {
			t.Fatalf("updated row text = %q, want %q", got, "a-updated")
		}

		dom.Env().AssertNoLeaks()
	})

	t.Run("DerivedList Deps plus source changes in one rx.Batch", func(t *testing.T) {
		src := rx.NewKeyedList([]listItem{
			{ID: 1, Label: "a", Score: 30},
			{ID: 2, Label: "b", Score: 10},
			{ID: 3, Label: "c", Score: 20},
		}, itemKey)
		minScore := rx.New(0)
		rebuilds := 0
		var rowsCalls, reorders *int

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[listItem]{
				Deps:      func(tr *rx.Track) { minScore.Get(tr) },
				Filter:    func(it listItem) bool { return it.Score >= minScore.Peek() },
				Compare:   func(a, b listItem) int { return cmp.Compare(a.Score, b.Score) },
				OnRebuild: func(_ rx.RebuildStats) { rebuilds++ },
			})
			var fn *view.ForNode
			fn, rowsCalls, reorders = wrapForCounter(h.For(derived, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				return h.Li(h.Data("key", strconv.Itoa(item.Peek().ID)), h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }))
			}))
			return h.Ul(fn)
		})

		baseRebuilds, baseRows, baseReorders := rebuilds, *rowsCalls, *reorders

		rx.Batch(dom.Env().Ctx(), func() {
			minScore.Set(15)
			src.Append(listItem{ID: 4, Label: "d", Score: 25})
			src.UpdateKey(1, func(it *listItem) { it.Score = 50 })
			src.RemoveKey(2)
		})
		dom.Flush()

		if got := rebuilds - baseRebuilds; got != 1 {
			t.Fatalf("DerivedList rebuilds in batch = %d, want 1", got)
		}
		if got := *rowsCalls - baseRows; got != 1 {
			t.Fatalf("ForNode.Rows calls in batch = %d, want 1", got)
		}
		if got := *reorders - baseReorders; got != 1 {
			t.Fatalf("BeforeReorder commits in batch = %d, want 1", got)
		}

		els := dom.QueryAll("li")
		keys := make([]string, len(els))
		for i, el := range els {
			keys[i], _ = el.Attr("data-key")
		}
		if want := []string{"3", "4", "1"}; !slices.Equal(keys, want) {
			t.Fatalf("final derived keys = %v, want %v", keys, want)
		}

		dom.Env().AssertNoLeaks()
	})

	t.Run("DerivedList incremental source mutations in one rx.Batch", func(t *testing.T) {
		src := rx.NewKeyedList([]listItem{
			{ID: 1, Label: "a", Score: 10},
			{ID: 2, Label: "b", Score: 20},
			{ID: 3, Label: "c", Score: 30},
		}, itemKey)
		var rowsCalls, reorders *int
		var stats []rx.RebuildStats

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[listItem]{
				Compare:   func(a, b listItem) int { return cmp.Compare(a.Score, b.Score) },
				OnRebuild: func(st rx.RebuildStats) { stats = append(stats, st) },
			})
			var fn *view.ForNode
			fn, rowsCalls, reorders = wrapForCounter(h.For(derived, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				return h.Li(h.Data("key", strconv.Itoa(item.Peek().ID)), h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }))
			}))
			return h.Ul(fn)
		})

		baseRows, baseReorders, baseStats := *rowsCalls, *reorders, len(stats)

		rx.Batch(dom.Env().Ctx(), func() {
			src.Append(listItem{ID: 4, Label: "d", Score: 15})
			src.Append(listItem{ID: 5, Label: "e", Score: 5})
			src.UpdateKey(1, func(it *listItem) { it.Score = 40 })
		})
		dom.Flush()

		if got := len(stats) - baseStats; got != 1 {
			t.Fatalf("DerivedList flushes in batch = %d, want 1", got)
		}
		if !stats[len(stats)-1].Incremental {
			t.Fatalf("expected incremental flush for batched Append+UpdateKey, got %+v", stats[len(stats)-1])
		}
		if got := *rowsCalls - baseRows; got != 1 {
			t.Fatalf("ForNode.Rows calls in batch = %d, want 1", got)
		}
		if got := *reorders - baseReorders; got != 1 {
			t.Fatalf("BeforeReorder commits in batch = %d, want 1", got)
		}

		els := dom.QueryAll("li")
		keys := make([]string, len(els))
		for i, el := range els {
			keys[i], _ = el.Attr("data-key")
		}
		if want := []string{"5", "4", "2", "3", "1"}; !slices.Equal(keys, want) {
			t.Fatalf("final keys = %v, want %v", keys, want)
		}

		dom.Env().AssertNoLeaks()
	})

	t.Run("BatchMicrotask coalesces mutations into one DOM commit", func(t *testing.T) {
		list := rx.NewKeyedList([]listItem{
			{ID: 1, Label: "a"},
			{ID: 2, Label: "b"},
		}, itemKey)
		forNode, rowsCalls, reorders := wrapForCounter(h.For(list, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			return h.Li(h.Data("key", strconv.Itoa(item.Peek().ID)), h.T(item.Peek().Label))
		}))

		dom := testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Ul(forNode)
		})
		baseRows, baseReorders := *rowsCalls, *reorders

		rx.BatchMicrotask(dom.Env().Ctx(), func() {
			list.Append(listItem{ID: 3, Label: "c"})
		})
		rx.BatchMicrotask(dom.Env().Ctx(), func() {
			list.Append(listItem{ID: 4, Label: "d"})
		})
		rx.BatchMicrotask(dom.Env().Ctx(), func() {
			list.MoveKey(4, 0)
		})
		rx.FlushMicrotasks(dom.Env().Ctx())
		dom.Flush()

		if got := *rowsCalls - baseRows; got != 1 {
			t.Fatalf("ForNode.Rows calls in microtask batch = %d, want 1", got)
		}
		if got := *reorders - baseReorders; got != 1 {
			t.Fatalf("BeforeReorder commits in microtask batch = %d, want 1", got)
		}

		dom.Env().AssertNoLeaks()
	})

	t.Run("virtual.List Append plus ScrollToOffset in one rx.Batch", func(t *testing.T) {
		items := make([]listItem, 50)
		for i := range items {
			items[i] = listItem{ID: i, Label: "r" + strconv.Itoa(i)}
		}
		list := rx.NewKeyedList(items, itemKey)
		ctrl := virtual.NewScrollController()
		var rowsCalls, reorders *int

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			node := virtual.List(ctx, list, virtual.Options{
				ItemHeight:     40,
				ViewportHeight: 160,
				Overscan:       1,
				Controller:     ctrl,
			}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				return h.Div(h.Data("key", strconv.Itoa(item.Peek().ID)), h.T(item.Peek().Label))
			})
			_, rowsCalls, reorders = wrapForCounter(findForNode(t, node))
			return node
		})
		baseRows, baseReorders := *rowsCalls, *reorders

		rx.Batch(dom.Env().Ctx(), func() {
			list.Append(listItem{ID: 50, Label: "r50"}, listItem{ID: 51, Label: "r51"})
			ctrl.ScrollToOffset(400)
		})
		dom.Flush()

		if got := *rowsCalls - baseRows; got != 1 {
			t.Fatalf("virtual ForNode.Rows calls in batch = %d, want 1", got)
		}
		if got := *reorders - baseReorders; got != 1 {
			t.Fatalf("virtual BeforeReorder commits in batch = %d, want 1", got)
		}

		dom.Env().AssertNoLeaks()
	})
}

func TestBatchNoOpDoesNotCommit(t *testing.T) {
	list := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "a"},
		{ID: 2, Label: "b"},
		{ID: 3, Label: "c"},
	}, itemKey)
	forNode, rowsCalls, reorders := wrapForCounter(h.For(list, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
		return h.Li(h.Data("key", strconv.Itoa(item.Peek().ID)), h.T(item.Peek().Label))
	}))

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Ul(forNode)
	})
	baseRows, baseReorders := *rowsCalls, *reorders

	rx.Batch(dom.Env().Ctx(), func() {
		list.UpdateKey(1, func(it *listItem) { it.Label = "a" })
		list.MoveKey(2, 1)
		list.RemoveKey(999)
	})
	dom.Flush()

	if got := *rowsCalls - baseRows; got != 0 {
		t.Fatalf("ForNode.Rows calls on no-op batch = %d, want 0", got)
	}
	if got := *reorders - baseReorders; got != 0 {
		t.Fatalf("BeforeReorder commits on no-op batch = %d, want 0", got)
	}

	dom.Env().AssertNoLeaks()
}
