//go:build !js || !wasm

package lists_test

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

func makeListItems(n int) []listItem {
	items := make([]listItem, n)
	for i := range items {
		items[i] = listItem{
			ID:    i,
			Label: "item-" + strconv.Itoa(i),
			Group: "g" + strconv.Itoa(i%4),
			Score: i,
		}
	}
	return items
}

func findCSSVar(t *testing.T, dom *testkit.TestDOM, varName string) string {
	t.Helper()
	for _, el := range dom.QueryAll("div") {
		if v, ok := el.CSSVar(varName); ok {
			return v
		}
	}
	t.Fatalf("CSS var %q not found on any div", varName)
	return ""
}

func TestVirtualListMountAndWindowing(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(200), itemKey)
	renderCalls := 0

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return virtual.List(ctx, list, virtual.Options{
			ItemHeight: 40,
			Overscan:   2,
			Height:     css.Px(160), // derives ViewportHeight = 160 -> 4 visible + 2 overscan = 6 rows
			ContainerItems: []h.Item{
				h.Attr("data-testid", "virt"),
			},
		}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			renderCalls++
			return h.Div(
				h.Data("testid", "vrow"),
				h.Data("key", strconv.Itoa(item.Peek().ID)),
				h.Text(func(tr *rx.Track) string { return item.Get(tr).Label }),
			)
		})
	})

	if !dom.ByTestID("virt").Exists() {
		t.Fatal("missing virtual list container")
	}
	rows := dom.QueryAll("[data-testid=vrow]")
	if len(rows) != 6 {
		t.Fatalf("mounted rows = %d, want 6", len(rows))
	}
	if renderCalls != 6 {
		t.Fatalf("renderCalls = %d, want 6", renderCalls)
	}
	if got := findCSSVar(t, dom, "--fw-virt-total"); got != "8000px" {
		t.Fatalf("--fw-virt-total = %q, want %q", got, "8000px")
	}
	if got := findCSSVar(t, dom, "--fw-virt-offset"); got != "0px" {
		t.Fatalf("--fw-virt-offset = %q, want %q", got, "0px")
	}

	dom.Env().AssertNoLeaks()
}

func TestVirtualListScrollControllerIdentityAndVars(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(100), itemKey)
	ctrl := virtual.NewScrollController()
	var nextInst, mounts, unmounts int

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return virtual.List(ctx, list, virtual.Options{
			ItemHeight:     50,
			ViewportHeight: 200, // 4 visible
			Overscan:       2,
			Controller:     ctrl,
		}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			key := strconv.Itoa(item.Peek().ID)
			return h.Div(
				h.Data("testid", "vrow"),
				h.Data("key", key),
				h.OnMount(func(_ context.Context, el *h.ElRef) {
					nextInst++
					mounts++
					el.SetData("instance", strconv.Itoa(nextInst))
				}),
				h.OnUnmount(func(_ *h.ElRef) { unmounts++ }),
				h.Text(func(tr *rx.Track) string { return item.Get(tr).Label }),
			)
		})
	})

	// Initial window: [0:6]
	gotKeys, before := readRowInstances(t, dom, "[data-testid=vrow]")
	if want := []string{"0", "1", "2", "3", "4", "5"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("initial keys = %v, want %v", gotKeys, want)
	}

	// Small scroll to 150px (row 3..7 visible, overscan 2 -> [1:9]); rows 1..5 overlap and keep identity.
	ctrl.ScrollToOffset(150)
	dom.Flush()
	gotKeys, afterSmall := readRowInstances(t, dom, "[data-testid=vrow]")
	if want := []string{"1", "2", "3", "4", "5", "6", "7", "8"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after scroll(150) keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, before, afterSmall, []string{"1", "2", "3", "4", "5"})
	if got := findCSSVar(t, dom, "--fw-virt-offset"); got != "50px" {
		t.Fatalf("--fw-virt-offset = %q, want %q", got, "50px")
	}
	if mounts != 9 || unmounts != 1 {
		t.Fatalf("after small scroll mounts=%d unmounts=%d, want 9 1", mounts, unmounts)
	}

	// ScrollToIndex(50) -> scrollTop=2500 -> visible [50:54], overscan 2 -> [48:56], offset=2400px.
	ctrl.ScrollToIndex(50)
	dom.Flush()
	gotKeys, _ = readRowInstances(t, dom, "[data-testid=vrow]")
	if want := []string{"48", "49", "50", "51", "52", "53", "54", "55"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after ScrollToIndex(50) keys = %v, want %v", gotKeys, want)
	}
	if got := findCSSVar(t, dom, "--fw-virt-offset"); got != "2400px" {
		t.Fatalf("--fw-virt-offset = %q, want %q", got, "2400px")
	}

	// ScrollToTop -> back to [0:6], offset=0px.
	ctrl.ScrollToTop()
	dom.Flush()
	gotKeys, _ = readRowInstances(t, dom, "[data-testid=vrow]")
	if want := []string{"0", "1", "2", "3", "4", "5"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after ScrollToTop keys = %v, want %v", gotKeys, want)
	}
	if got := findCSSVar(t, dom, "--fw-virt-offset"); got != "0px" {
		t.Fatalf("--fw-virt-offset = %q, want %q", got, "0px")
	}

	dom.Env().AssertNoLeaks()
}

func TestVirtualListDOMScrollEvent(t *testing.T) {
	// Regression for #13 item 4: native scroll events carry their offset in ScrollTop.

	list := rx.NewKeyedList(makeListItems(100), itemKey)
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return virtual.List(ctx, list, virtual.Options{
			ItemHeight:     50,
			ViewportHeight: 200,
			Overscan:       1,
			ContainerItems: []h.Item{h.Attr("data-testid", "virt")},
		}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			return h.Div(h.Data("testid", "vrow"), h.Data("key", strconv.Itoa(item.Peek().ID)), h.T(item.Peek().Label))
		})
	})

	dom.ByTestID("virt").DispatchEvent("scroll", view.EventData{ScrollTop: 1000})
	if got := findCSSVar(t, dom, "--fw-virt-offset"); got != "950px" {
		t.Fatalf("--fw-virt-offset after DOM scroll event = %q, want %q", got, "950px")
	}
	rows := dom.QueryAll("[data-testid=vrow]")
	firstKey, _ := rows[0].Attr("data-key")
	if firstKey != "19" {
		t.Fatalf("first visible row key after scroll(1000) = %q, want %q", firstKey, "19")
	}

	dom.Env().AssertNoLeaks()
}

func TestVirtualListResizeObserverUpdate(t *testing.T) {
	t.Skip("BUG(#13): the list observes the ElRef from its own h.OnMount (virtual/virtual.go:520, a live ref cleared on owner dispose), but this test triggers on the user ref from ContainerItems, a different pointer. The mock keys are that pointer, and no API lets a test reach the observed key yet")

	list := rx.NewKeyedList(makeListItems(100), itemKey)
	var containerRef h.ElRef

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return virtual.List(ctx, list, virtual.Options{
			ItemHeight:     50,
			ViewportHeight: 100, // 2 visible + 1 overscan = 3 rows
			Overscan:       1,
			ContainerItems: []h.Item{h.Ref(&containerRef)},
		}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			return h.Div(h.Data("testid", "vrow"), h.Data("key", strconv.Itoa(item.Peek().ID)), h.T(item.Peek().Label))
		})
	})

	if got := countRows(dom, "[data-testid=vrow]"); got != 3 {
		t.Fatalf("initial rows = %d, want 3", got)
	}

	dom.Env().Observers().TriggerResize(&containerRef, observers.SizeEntry{Width: 400, Height: 300})
	dom.Flush()

	// After resize to 300px: 6 visible + 1 overscan = 7 rows.
	if got := countRows(dom, "[data-testid=vrow]"); got != 7 {
		t.Fatalf("rows after resize to 300px = %d, want 7", got)
	}

	dom.Env().AssertNoLeaks()
}

func TestVirtualListDerivedListIntegration(t *testing.T) {
	src := rx.NewKeyedList(makeListItems(100), itemKey)
	minScore := rx.New(0)
	desc := rx.New(false)
	ctrl := virtual.NewScrollController()
	var nextInst int

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[listItem]{
			Deps: func(tr *rx.Track) {
				minScore.Get(tr)
				desc.Get(tr)
			},
			Filter: func(it listItem) bool { return it.Score >= minScore.Peek() },
			Compare: func(a, b listItem) int {
				if desc.Peek() {
					return cmp.Compare(b.Score, a.Score)
				}
				return cmp.Compare(a.Score, b.Score)
			},
		})
		return virtual.List(ctx, derived, virtual.Options{
			ItemHeight:     50,
			ViewportHeight: 200,
			Overscan:       1,
			Controller:     ctrl,
		}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			key := strconv.Itoa(item.Peek().ID)
			return h.Div(
				h.Data("testid", "vrow"),
				h.Data("key", key),
				h.OnMount(func(_ context.Context, el *h.ElRef) {
					nextInst++
					el.SetData("instance", strconv.Itoa(nextInst))
				}),
				h.Text(func(tr *rx.Track) string { return item.Get(tr).Label }),
			)
		})
	})

	// Scroll to middle (item 40..44, overscan 1 -> [39:45]).
	ctrl.ScrollToIndex(40)
	dom.Flush()
	gotKeys, before := readRowInstances(t, dom, "[data-testid=vrow]")
	if want := []string{"39", "40", "41", "42", "43", "44"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("scrolled keys = %v, want %v", gotKeys, want)
	}

	// Filter shrinks list to 3 items (97, 98, 99) while scrollTop is still 2000px: window must clamp, not render blank.
	minScore.Set(97)
	dom.Flush()
	gotKeys, _ = readRowInstances(t, dom, "[data-testid=vrow]")
	if want := []string{"97", "98", "99"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("clamped filtered keys = %v, want %v", gotKeys, want)
	}
	if got := findCSSVar(t, dom, "--fw-virt-total"); got != "150px" {
		t.Fatalf("--fw-virt-total after filter = %q, want %q", got, "150px")
	}
	if got := findCSSVar(t, dom, "--fw-virt-offset"); got != "0px" {
		t.Fatalf("--fw-virt-offset after clamp = %q, want %q", got, "0px")
	}

	// Reverse sort keeps exact DOM nodes for 97, 98, 99.
	_, beforeReverse := readRowInstances(t, dom, "[data-testid=vrow]")
	desc.Set(true)
	dom.Flush()
	gotKeys, afterReverse := readRowInstances(t, dom, "[data-testid=vrow]")
	if want := []string{"99", "98", "97"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("reversed keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, beforeReverse, afterReverse, []string{"97", "98", "99"})
	_ = before

	dom.Env().AssertNoLeaks()
}

func TestVirtualListVariableHeightIntegration(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(40), itemKey)
	ctrl := virtual.NewScrollController()

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return virtual.List(ctx, list, virtual.Options{
			ItemHeight:     50, // fallback for invalid heights
			ViewportHeight: 150,
			Overscan:       1,
			Controller:     ctrl,
			ItemHeightFn: func(index int) float64 {
				if index == 2 {
					return -10 // falls back to 50
				}
				if index == 4 {
					return math.NaN() // falls back to 50
				}
				if index%2 == 0 {
					return 30
				}
				return 70
			},
		}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			return h.Div(
				h.Data("testid", "vrow"),
				h.Data("key", strconv.Itoa(item.Peek().ID)),
				h.T(item.Peek().Label),
			)
		})
	})

	// Base 40 rows = 20*30 + 20*70 = 2000; indices 2 & 4 replace 30 with 50 (+20 each) => 2040px.
	if got := findCSSVar(t, dom, "--fw-virt-total"); got != "2040px" {
		t.Fatalf("--fw-virt-total = %q, want %q", got, "2040px")
	}

	// Row 5 offset: 30(0) + 70(1) + 50(2) + 70(3) + 50(4) = 270px.
	// With overscan 1, Start=4 -> OffsetTop = 220px.
	ctrl.ScrollToIndex(5)
	dom.Flush()
	if got := findCSSVar(t, dom, "--fw-virt-offset"); got != "220px" {
		t.Fatalf("--fw-virt-offset after ScrollToIndex(5) = %q, want %q", got, "220px")
	}
	rows := dom.QueryAll("[data-testid=vrow]")
	if len(rows) == 0 {
		t.Fatal("expected visible rows after ScrollToIndex(5)")
	}
	firstKey, _ := rows[0].Attr("data-key")
	if firstKey != "4" {
		t.Fatalf("first rendered key = %q, want %q", firstKey, "4")
	}

	dom.Env().AssertNoLeaks()
}

func TestVirtualListSSRAndHydrateRoundTrip(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(100), itemKey)
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		return virtual.List(ctx, list, virtual.Options{
			ItemHeight:     40,
			ViewportHeight: 200, // 5 visible + 2 overscan = 7 rows
			Overscan:       2,
		}, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
			return h.Div(
				h.Data("testid", "vrow"),
				h.Data("key", strconv.Itoa(item.Peek().ID)),
				h.Text(func(tr *rx.Track) string { return item.Get(tr).Label }),
			)
		})
	})

	a := app.New(mux, app.WithBuildHash("it-lists-virtual-ssr"))
	dom := testkit.RoundTripHydrate(t, a, "/")

	if got := countRows(dom, "[data-testid=vrow]"); got != 7 {
		t.Fatalf("hydrated virtual row count = %d, want 7", got)
	}
	dom.Env().AssertNoLeaks()
}
