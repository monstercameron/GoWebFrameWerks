package virtual

import (
	"context"
	"math"
	"runtime"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

func TestComputeRange(t *testing.T) {
	tests := []struct {
		name           string
		scrollTop      float64
		viewportHeight float64
		itemHeight     float64
		totalCount     int
		overscan       int
		want           Range
	}{
		{
			name:           "empty list",
			scrollTop:      0,
			viewportHeight: 400,
			itemHeight:     40,
			totalCount:     0,
			overscan:       5,
			want:           Range{Start: 0, End: 0, OffsetTop: 0, TotalHeight: 0},
		},
		{
			name:           "negative total count",
			scrollTop:      100,
			viewportHeight: 400,
			itemHeight:     40,
			totalCount:     -3,
			overscan:       5,
			want:           Range{Start: 0, End: 0, OffsetTop: 0, TotalHeight: 0},
		},
		{
			name:           "zero item height",
			scrollTop:      0,
			viewportHeight: 400,
			itemHeight:     0,
			totalCount:     100,
			overscan:       5,
			want:           Range{Start: 0, End: 0, OffsetTop: 0, TotalHeight: 0},
		},
		{
			name:           "nan item height",
			scrollTop:      0,
			viewportHeight: 400,
			itemHeight:     math.NaN(),
			totalCount:     100,
			overscan:       5,
			want:           Range{Start: 0, End: 0, OffsetTop: 0, TotalHeight: 0},
		},
		{
			name:           "inf item height",
			scrollTop:      0,
			viewportHeight: 400,
			itemHeight:     math.Inf(1),
			totalCount:     100,
			overscan:       5,
			want:           Range{Start: 0, End: 0, OffsetTop: 0, TotalHeight: 0},
		},
		{
			name:           "top no overscan",
			scrollTop:      0,
			viewportHeight: 200,
			itemHeight:     50,
			totalCount:     100,
			overscan:       0,
			want:           Range{Start: 0, End: 4, OffsetTop: 0, TotalHeight: 5000},
		},
		{
			name:           "partial top item no overscan",
			scrollTop:      25,
			viewportHeight: 200,
			itemHeight:     50,
			totalCount:     100,
			overscan:       0,
			want:           Range{Start: 0, End: 5, OffsetTop: 0, TotalHeight: 5000},
		},
		{
			name:           "exact second item no overscan",
			scrollTop:      50,
			viewportHeight: 200,
			itemHeight:     50,
			totalCount:     100,
			overscan:       0,
			want:           Range{Start: 1, End: 5, OffsetTop: 50, TotalHeight: 5000},
		},
		{
			name:           "middle with overscan",
			scrollTop:      1000,
			viewportHeight: 200,
			itemHeight:     50,
			totalCount:     100,
			overscan:       5,
			want:           Range{Start: 15, End: 29, OffsetTop: 750, TotalHeight: 5000},
		},
		{
			name:           "near bottom clamped",
			scrollTop:      4900,
			viewportHeight: 200,
			itemHeight:     50,
			totalCount:     100,
			overscan:       5,
			want:           Range{Start: 91, End: 100, OffsetTop: 4550, TotalHeight: 5000},
		},
		{
			name:           "scrolled past bottom clamped",
			scrollTop:      10000,
			viewportHeight: 200,
			itemHeight:     50,
			totalCount:     100,
			overscan:       2,
			want:           Range{Start: 94, End: 100, OffsetTop: 4700, TotalHeight: 5000},
		},
		{
			name:           "scrolled past bottom no overscan renders full bottom viewport",
			scrollTop:      10000,
			viewportHeight: 200,
			itemHeight:     50,
			totalCount:     100,
			overscan:       0,
			want:           Range{Start: 96, End: 100, OffsetTop: 4800, TotalHeight: 5000},
		},
		{
			name:           "scrolled past bottom when list smaller than viewport",
			scrollTop:      500,
			viewportHeight: 500,
			itemHeight:     40,
			totalCount:     3,
			overscan:       0,
			want:           Range{Start: 0, End: 3, OffsetTop: 0, TotalHeight: 120},
		},
		{
			name:           "negative scroll and viewport and overscan clamped",
			scrollTop:      -100,
			viewportHeight: -50,
			itemHeight:     50,
			totalCount:     10,
			overscan:       -2,
			want:           Range{Start: 0, End: 0, OffsetTop: 0, TotalHeight: 500},
		},
		{
			name:           "nan scroll and viewport clamped",
			scrollTop:      math.NaN(),
			viewportHeight: math.NaN(),
			itemHeight:     40,
			totalCount:     10,
			overscan:       3,
			want:           Range{Start: 0, End: 3, OffsetTop: 0, TotalHeight: 400},
		},
		{
			name:           "small list smaller than viewport",
			scrollTop:      0,
			viewportHeight: 500,
			itemHeight:     40,
			totalCount:     3,
			overscan:       5,
			want:           Range{Start: 0, End: 3, OffsetTop: 0, TotalHeight: 120},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeRange(tc.scrollTop, tc.viewportHeight, tc.itemHeight, tc.totalCount, tc.overscan)
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

type listTree struct {
	container *view.ElementNode
	spacer    *view.ElementNode
	window    *view.ElementNode
	forNode   *view.ForNode
	totalVar  view.DynamicCSSVarItem
	offsetVar view.DynamicCSSVarItem
	scrollEv  view.EventHandler
	mountHook view.MountHook
	refBind   view.RefBinding
}

func inspectListTree(t *testing.T, node h.Node) listTree {
	t.Helper()
	container, ok := node.(*view.ElementNode)
	if !ok || container.Tag != "div" {
		t.Fatalf("expected outer div ElementNode, got %T", node)
	}

	var out listTree
	out.container = container

	for _, it := range container.Items {
		switch v := it.(type) {
		case view.EventHandler:
			if v.Event == "scroll" {
				out.scrollEv = v
			}
		case view.MountHook:
			out.mountHook = v
		case view.RefBinding:
			out.refBind = v
		case *view.ElementNode:
			out.spacer = v
		case view.Attr:
			if v.Name == "style" {
				t.Fatalf("unexpected inline style attribute on container")
			}
		}
	}
	if out.spacer == nil {
		t.Fatal("missing spacer ElementNode")
	}

	for _, it := range out.spacer.Items {
		switch v := it.(type) {
		case view.DynamicCSSVarItem:
			if v.VarName == "--fw-virt-total" {
				out.totalVar = v
			}
		case *view.ElementNode:
			out.window = v
		case view.Attr:
			if v.Name == "style" {
				t.Fatalf("unexpected inline style attribute on spacer")
			}
		}
	}
	if out.totalVar.Eval == nil {
		t.Fatal("missing --fw-virt-total DynamicCSSVarItem")
	}
	if out.window == nil {
		t.Fatal("missing window ElementNode")
	}

	for _, it := range out.window.Items {
		switch v := it.(type) {
		case view.DynamicCSSVarItem:
			if v.VarName == "--fw-virt-offset" {
				out.offsetVar = v
			}
		case *view.ForNode:
			out.forNode = v
		case view.Attr:
			if v.Name == "style" {
				t.Fatalf("unexpected inline style attribute on window")
			}
		}
	}
	if out.offsetVar.Eval == nil {
		t.Fatal("missing --fw-virt-offset DynamicCSSVarItem")
	}
	if out.forNode == nil {
		t.Fatal("missing ForNode")
	}
	return out
}

func makeItems(n int) []int {
	items := make([]int, n)
	for i := range items {
		items[i] = i
	}
	return items
}

func TestListNilAndFallbackContext(t *testing.T) {
	list := rx.NewKeyedList(makeItems(5), func(v int) int { return v })

	if got := List[int, int](context.Background(), nil, Options{}, func(context.Context, rx.Read[int], rx.Read[int]) h.Node {
		return h.Div()
	}); got != h.None() {
		t.Fatalf("got %T, want view.NoneNode for nil list", got)
	}

	if got := List[int, int](context.Background(), list, Options{}, nil); got != h.None() {
		t.Fatalf("got %T, want view.NoneNode for nil render", got)
	}

	// Context without rx.Owner should still work without panicking.
	node := List(context.Background(), list, Options{
		ItemHeight:     40,
		Overscan:       -1, // defaults to 5
		ViewportHeight: -10,
	}, func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
		return h.Div(h.Int(item.Peek()))
	})

	tree := inspectListTree(t, node)
	rows := tree.forNode.Rows(rx.Untracked())
	if len(rows) != 5 {
		t.Fatalf("got %d rows, want 5", len(rows))
	}
	if got := tree.totalVar.Eval(rx.Untracked()); got != "200px" {
		t.Fatalf("got total %q, want %q", got, "200px")
	}
}

func TestListWindowingAndMutations(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	items := makeItems(1000)
	list := rx.NewKeyedList(items, func(v int) int { return v })

	renderCalls := 0
	node := List(ctx, list, Options{
		ItemHeight:     40,
		ViewportHeight: 200,
		// Overscan omitted -> defaults to 5
	}, func(_ context.Context, item rx.Read[int], idx rx.Read[int]) h.Node {
		renderCalls++
		return h.Div(h.BindInt(item.Get), h.T(":"), h.BindInt(idx.Get))
	})

	tree := inspectListTree(t, node)
	if !tree.scrollEv.Passive {
		t.Fatal("expected passive scroll event handler")
	}

	// Initial window: viewport 200 / 40 = 5 visible + 5 overscan = 10 rows [0:10].
	rows := tree.forNode.Rows(rx.Untracked())
	if len(rows) != 10 {
		t.Fatalf("got %d rows, want 10", len(rows))
	}
	if rows[0].Key != "0" || rows[9].Key != "9" {
		t.Fatalf("got keys [%s..%s], want [0..9]", rows[0].Key, rows[9].Key)
	}
	if got := tree.totalVar.Eval(rx.Untracked()); got != "40000px" {
		t.Fatalf("got total %q, want %q", got, "40000px")
	}
	if got := tree.offsetVar.Eval(rx.Untracked()); got != "0px" {
		t.Fatalf("got offset %q, want %q", got, "0px")
	}

	// Render the 10 visible rows and verify renderCalls == 10 (not 1000).
	for _, r := range rows {
		_ = r.Render(ctx)
	}
	if renderCalls != 10 {
		t.Fatalf("got %d renderCalls, want 10", renderCalls)
	}

	// Append items and verify total height updates.
	list.Append(1000, 1001)
	if got := tree.totalVar.Eval(rx.Untracked()); got != "40080px" {
		t.Fatalf("got total %q after append, want %q", got, "40080px")
	}

	// Per-row update does not change row count or keys.
	updated := list.UpdateKey(0, func(v *int) { *v = 4242 })
	if !updated {
		t.Fatal("expected UpdateKey(0) to return true")
	}
	item0, ok := list.PeekKey(0)
	if !ok || item0 != 4242 {
		t.Fatalf("got item0=%d ok=%v, want 4242 true", item0, ok)
	}

	// Clear list -> 0 rows, 0px total.
	list.Clear()
	rows = tree.forNode.Rows(rx.Untracked())
	if len(rows) != 0 {
		t.Fatalf("got %d rows after Clear, want 0", len(rows))
	}
	if got := tree.totalVar.Eval(rx.Untracked()); got != "0px" {
		t.Fatalf("got total %q after Clear, want %q", got, "0px")
	}
}

func TestListScrollAndResizeReactivity(t *testing.T) {
	mocks := observers.NewMocks()
	ctx, owner := rx.NewRootContext(observers.WithMocks(context.Background(), mocks))
	t.Cleanup(owner.Dispose)

	list := rx.NewKeyedList(makeItems(500), func(v int) int { return v })
	st := newListState(ctx, list, Options{
		ItemHeight:     50,
		Overscan:       2,
		ViewportHeight: 200,
	})

	// Initial range: [0:6] (4 visible + 2 overscan).
	if r := st.rangeAt(rx.Untracked()); r.Start != 0 || r.End != 6 || r.OffsetTop != 0 || r.TotalHeight != 25000 {
		t.Fatalf("unexpected initial range: %+v", r)
	}

	// Scroll to 1000px (item 20..24 visible, overscan 2 -> [18:26]).
	st.scrollTop.Set(1000)
	if r := st.rangeAt(rx.Untracked()); r.Start != 18 || r.End != 26 || r.OffsetTop != 900 {
		t.Fatalf("unexpected scrolled range: %+v", r)
	}

	// Resize viewport to 400px (item 20..28 visible, overscan 2 -> [18:30]).
	st.viewportHeight.Set(400)
	if r := st.rangeAt(rx.Untracked()); r.Start != 18 || r.End != 30 || r.OffsetTop != 900 {
		t.Fatalf("unexpected resized range: %+v", r)
	}

	// Shrinking list while scrolled far down clamps scrollTop to maxScroll (no blank window).
	st.scrollTop.Set(20000)
	list.SetAll(makeItems(10)) // totalHeight=500, viewportHeight=400 -> maxScroll=100 -> visible [2:10], overscan 2 -> [0:10]
	if r := st.rangeAt(rx.Untracked()); r.Start != 0 || r.End != 10 || r.OffsetTop != 0 || r.TotalHeight != 500 {
		t.Fatalf("unexpected shrunk list range: %+v", r)
	}

	// Also exercise List's scroll EventHandler and MountHook wiring.
	node := List(ctx, list, Options{
		ItemHeight:     50,
		Overscan:       2,
		ViewportHeight: 200,
	}, func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
		return h.Div(h.T(strconv.Itoa(item.Peek())))
	})
	tree := inspectListTree(t, node)
	tree.refBind.Bind(nil)
	tree.scrollEv.Fn(view.EventData{})
	tree.mountHook.Fn(ctx, nil)
}

func TestNativeHelpers(t *testing.T) {
	if got := observeTarget(nil); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
	var ref h.ElRef
	if runtime.GOOS == "js" {
		if got := observeTarget(&ref); got != nil {
			t.Fatalf("got %v, want nil for unmounted wasm ElRef", got)
		}
	} else if got := observeTarget(&ref); got != &ref {
		t.Fatalf("got %v, want %v", got, &ref)
	}
	if got := readScrollTop(h.Event{}, &ref); got != 0 {
		t.Fatalf("got %v, want 0", got)
	}
	if got := readClientHeight(&ref); got != 0 {
		t.Fatalf("got %v, want 0", got)
	}
}
