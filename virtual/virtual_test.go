package virtual

import (
	"context"
	"math"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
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

func TestComputeVariableRange(t *testing.T) {
	uniform := func(n int, h float64) []float64 {
		out := make([]float64, n+1)
		for i := 0; i < n; i++ {
			out[i+1] = float64(i+1) * h
		}
		return out
	}

	// Verify uniform offsets match ComputeRange identically across edge cases.
	uniformCases := []struct {
		name           string
		scrollTop      float64
		viewportHeight float64
		itemHeight     float64
		totalCount     int
		overscan       int
	}{
		{"top no overscan", 0, 200, 50, 100, 0},
		{"partial top item", 25, 200, 50, 100, 0},
		{"exact second item", 50, 200, 50, 100, 0},
		{"middle with overscan", 1000, 200, 50, 100, 5},
		{"near bottom clamped", 4900, 200, 50, 100, 5},
		{"past bottom clamped", 10000, 200, 50, 100, 2},
		{"past bottom no overscan", 10000, 200, 50, 100, 0},
		{"small list past bottom", 500, 500, 40, 3, 0},
		{"negative clamped", -100, -50, 50, 10, -2},
		{"nan scroll and viewport", math.NaN(), math.NaN(), 40, 10, 3},
		{"list smaller than viewport", 0, 500, 40, 3, 5},
	}
	for _, tc := range uniformCases {
		t.Run("uniform/"+tc.name, func(t *testing.T) {
			want := ComputeRange(tc.scrollTop, tc.viewportHeight, tc.itemHeight, tc.totalCount, tc.overscan)
			got := ComputeVariableRange(tc.scrollTop, tc.viewportHeight, uniform(tc.totalCount, tc.itemHeight), tc.overscan)
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}

	// Variable heights: [30, 100, 50, 200, 40] -> offsets [0, 30, 130, 180, 380, 420].
	varOffsets := []float64{0, 30, 130, 180, 380, 420}
	varTests := []struct {
		name           string
		scrollTop      float64
		viewportHeight float64
		offsets        []float64
		overscan       int
		want           Range
	}{
		{
			name:           "nil offsets",
			scrollTop:      0,
			viewportHeight: 200,
			offsets:        nil,
			overscan:       5,
			want:           Range{},
		},
		{
			name:           "single element offsets (0 items)",
			scrollTop:      0,
			viewportHeight: 200,
			offsets:        []float64{0},
			overscan:       5,
			want:           Range{},
		},
		{
			name:           "zero total height",
			scrollTop:      0,
			viewportHeight: 200,
			offsets:        []float64{0, 0, 0},
			overscan:       2,
			want:           Range{},
		},
		{
			name:           "nan total height",
			scrollTop:      0,
			viewportHeight: 200,
			offsets:        []float64{0, math.NaN()},
			overscan:       2,
			want:           Range{},
		},
		{
			name:           "top spans row 0 and partial row 1",
			scrollTop:      0,
			viewportHeight: 100,
			offsets:        varOffsets,
			overscan:       0,
			want:           Range{Start: 0, End: 2, OffsetTop: 0, TotalHeight: 420},
		},
		{
			name:           "exact row 1 span",
			scrollTop:      30,
			viewportHeight: 100,
			offsets:        varOffsets,
			overscan:       0,
			want:           Range{Start: 1, End: 2, OffsetTop: 30, TotalHeight: 420},
		},
		{
			name:           "partial row 2 through partial row 3 with overscan",
			scrollTop:      135,
			viewportHeight: 100,
			offsets:        varOffsets,
			overscan:       1,
			want:           Range{Start: 1, End: 5, OffsetTop: 30, TotalHeight: 420},
		},
		{
			name:           "clamped past bottom renders bottom viewport",
			scrollTop:      9999,
			viewportHeight: 150,
			offsets:        varOffsets,
			overscan:       0,
			want:           Range{Start: 3, End: 5, OffsetTop: 180, TotalHeight: 420},
		},
	}

	for _, tc := range varTests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeVariableRange(tc.scrollTop, tc.viewportHeight, tc.offsets, tc.overscan)
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestListHeightAndContainerItems(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	list := rx.NewKeyedList(makeItems(20), func(v int) int { return v })

	node := List(ctx, list, Options{
		ItemHeight:     40,
		ViewportHeight: 200,
		Height:         css.Px(360),
		ContainerItems: []h.Item{
			h.ID("virt-scroll"),
			h.Data("panel", "results"),
			h.Aria("label", "Items list"),
			h.Role("list"),
			tw.Class("overflow-x-hidden"),
		},
	}, func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
		return h.Div(h.Int(item.Peek()))
	})

	tree := inspectListTree(t, node)

	attrs := make(map[string]string)
	var styles []view.StyleItem
	for _, it := range tree.container.Items {
		switch v := it.(type) {
		case view.Attr:
			if v.Set {
				attrs[v.Name] = v.Value
			}
		case view.StyleItem:
			styles = append(styles, v)
		}
	}

	if attrs["id"] != "virt-scroll" {
		t.Fatalf("container id = %q, want %q", attrs["id"], "virt-scroll")
	}
	if attrs["data-panel"] != "results" {
		t.Fatalf("container data-panel = %q, want %q", attrs["data-panel"], "results")
	}
	if attrs["aria-label"] != "Items list" {
		t.Fatalf("container aria-label = %q, want %q", attrs["aria-label"], "Items list")
	}
	if attrs["role"] != "list" {
		t.Fatalf("container role = %q, want %q", attrs["role"], "list")
	}

	if len(styles) < 3 {
		t.Fatalf("expected containerStyle + Height + ContainerItems StyleItem, got %d style items", len(styles))
	}
	_, entries := css.MergeSheets(styles...)
	foundHeight := false
	foundOverflowX := false
	for _, e := range entries {
		if strings.Contains(e.CSS, "height:360px") {
			foundHeight = true
		}
		if strings.Contains(e.CSS, "overflow-x:hidden") {
			foundOverflowX = true
		}
	}
	if !foundHeight || !foundOverflowX {
		t.Fatalf("expected merged container styles to contain height:360px and overflow-x:hidden, got %+v", entries)
	}
}

func TestListVariableHeightRenderingScrollingAndMemoization(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	// 100 rows: even rows are 30px, odd rows are 70px -> pair sum = 100px, total = 5000px.
	// Row 3 returns invalid value (-5) to verify fallback to ItemHeight (50px -> delta -20px, total = 4980px).
	list := rx.NewKeyedList(makeItems(100), func(v int) int { return v })

	heightCalls := 0
	heightFn := func(index int) float64 {
		heightCalls++
		if index == 3 {
			return -5 // falls back to ItemHeight = 50
		}
		if index == 5 {
			return math.NaN() // falls back to ItemHeight = 50
		}
		if index == 7 {
			return math.Inf(1) // falls back to ItemHeight = 50
		}
		if index%2 == 0 {
			return 30
		}
		return 70
	}

	st := newListState(ctx, list, Options{
		ItemHeight:     50,
		Overscan:       2,
		ViewportHeight: 150,
		ItemHeightFn:   heightFn,
	})

	// Row heights:
	// 0:30 (0..30), 1:70 (30..100), 2:30 (100..130), 3:50 (130..180), 4:30 (180..210),
	// 5:50 (210..260), 6:30 (260..290), 7:50 (290..340), remaining 92 rows: 46*30 + 46*70 = 4600.
	// Total = 340 + 4600 = 4940.
	r0 := st.rangeAt(rx.Untracked())
	if r0.Start != 0 || r0.End != 6 || r0.OffsetTop != 0 || r0.TotalHeight != 4940 {
		t.Fatalf("unexpected initial variable range: %+v", r0)
	}
	if heightCalls != 100 {
		t.Fatalf("initial heightCalls = %d, want 100", heightCalls)
	}

	// Scrolling repeatedly and resizing viewport must NOT re-scan ItemHeightFn!
	for _, y := range []float64{30, 100, 135, 300, 1000, 2500, 4800, 210} {
		st.scrollTop.Set(y)
		_ = st.rangeAt(rx.Untracked())
	}
	st.viewportHeight.Set(250)
	_ = st.rangeAt(rx.Untracked())
	if heightCalls != 100 {
		t.Fatalf("scrolling/resizing re-scanned ItemHeightFn: calls = %d, want 100", heightCalls)
	}

	// Check exact range at scrollTop=210, viewportHeight=250 (viewBottom=460), overscan=2:
	// Row 5 is [210, 260) -> firstVisible = 5.
	// Row 6: [260, 290), Row 7: [290, 340), Row 8: [340, 370), Row 9: [370, 440), Row 10: [440, 470) -> endVisible = 11.
	// With overscan 2 -> [3:13], OffsetTop = offsets[3] = 130.
	rScrolled := st.rangeAt(rx.Untracked())
	if rScrolled.Start != 3 || rScrolled.End != 13 || rScrolled.OffsetTop != 130 || rScrolled.TotalHeight != 4940 {
		t.Fatalf("unexpected scrolled variable range: %+v", rScrolled)
	}

	// In-place row value update does not change OrderVersion or Len -> no re-scan.
	list.UpdateKey(0, func(v *int) { *v = 999 })
	_ = st.rangeAt(rx.Untracked())
	if heightCalls != 100 {
		t.Fatalf("UpdateKey re-scanned ItemHeightFn: calls = %d, want 100", heightCalls)
	}

	// Structural append changes OrderVersion + Len -> recomputes offsets once (+102 calls).
	list.Append(100, 101) // +30 +70 = +100 -> total 5040
	rAppended := st.rangeAt(rx.Untracked())
	if rAppended.TotalHeight != 5040 {
		t.Fatalf("after append TotalHeight = %v, want 5040", rAppended.TotalHeight)
	}
	if heightCalls != 202 {
		t.Fatalf("after append heightCalls = %d, want 202", heightCalls)
	}

	// Render through List(...) and verify CSS vars & visible rows.
	node := List(ctx, list, Options{
		ItemHeight:     50,
		Overscan:       1,
		ViewportHeight: 150,
		ItemHeightFn: func(index int) float64 {
			if index%2 == 0 {
				return 40
			}
			return 60
		},
	}, func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
		return h.Div(h.Int(item.Peek()))
	})
	tree := inspectListTree(t, node)
	// 102 items: 51*40 + 51*60 = 5100px.
	if got := tree.totalVar.Eval(rx.Untracked()); got != "5100px" {
		t.Fatalf("List variable totalVar = %q, want %q", got, "5100px")
	}
	if got := tree.offsetVar.Eval(rx.Untracked()); got != "0px" {
		t.Fatalf("List variable offsetVar = %q, want %q", got, "0px")
	}
	// Rows: 0:[0,40), 1:[40,100), 2:[100,140), 3:[140,200) -> visible [0:4], overscan 1 -> [0:5].
	rows := tree.forNode.Rows(rx.Untracked())
	if len(rows) != 5 {
		t.Fatalf("List variable rows len = %d, want 5", len(rows))
	}

	// Ownerless fallback context also caches offsets across scroll ticks.
	ownerlessCalls := 0
	ownerlessList := rx.NewKeyedList(makeItems(10), func(v int) int { return v })
	stOwnerless := newListState(context.Background(), ownerlessList, Options{
		ItemHeight:     40,
		Overscan:       1,
		ViewportHeight: 100,
		ItemHeightFn: func(index int) float64 {
			ownerlessCalls++
			return 40 + float64(index)*10
		},
	})
	_ = stOwnerless.rangeAt(rx.Untracked())
	stOwnerless.scrollTop.Set(120)
	_ = stOwnerless.rangeAt(rx.Untracked())
	stOwnerless.scrollTop.Set(240)
	_ = stOwnerless.rangeAt(rx.Untracked())
	if ownerlessCalls != 10 {
		t.Fatalf("ownerless scroll re-scanned ItemHeightFn: calls = %d, want 10", ownerlessCalls)
	}
}
