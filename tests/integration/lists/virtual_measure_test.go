//go:build !js || !wasm

package lists_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

func measuredRows(ctx context.Context, list *rx.KeyedList[int, listItem], opts virtual.Options) h.Node {
	opts.Measure = true
	opts.ItemHeight = 40
	opts.Overscan = 1
	opts.Height = css.Px(160)
	return virtual.List(ctx, list, opts, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
		return h.Div(
			h.Data("testid", "vrow"),
			h.Data("key", strconv.Itoa(item.Peek().ID)),
			h.Text(func(tr *rx.Track) string { return item.Get(tr).Label }),
		)
	})
}

func TestMeasuredListWindowing(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(200), itemKey)
	ctrl := virtual.NewScrollController()
	var container h.ElRef
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return measuredRows(ctx, list, virtual.Options{Controller: ctrl, ContainerRef: &container})
	})
	check := func(what, first string, rows int, before, after string) {
		t.Helper()
		dom.Flush()
		got := dom.QueryAll("[data-testid=vrow]")
		if len(got) != rows {
			t.Fatalf("%s: got %d rows, want %d", what, len(got), rows)
		}
		if key, _ := got[0].Attr("data-key"); key != first {
			t.Fatalf("%s: first row got %q, want %q", what, key, first)
		}
		if v := findCSSVar(t, dom, "--fw-virt-before"); v != before {
			t.Fatalf("%s: space before got %s, want %s", what, v, before)
		}
		if v := findCSSVar(t, dom, "--fw-virt-after"); v != after {
			t.Fatalf("%s: space after got %s, want %s", what, v, after)
		}
	}
	check("mount", "0", 5, "0px", "7800px")
	ctrl.ScrollToIndex(50)
	check("ScrollToIndex", "49", 6, "1960px", "5800px")
	list.Prepend(listItem{ID: -1}, listItem{ID: -2})
	check("Prepend", "49", 6, "2040px", "5800px")
	dom.Env().Observers().TriggerResize(&container, observers.SizeEntry{Width: 400, Height: 240})
	check("container resize", "49", 8, "2040px", "5720px")
	dom.Env().AssertNoLeaks()
}

func TestMeasuredListHydrates(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(ctx context.Context, _ *router.Context) h.Node {
		return measuredRows(ctx, rx.NewKeyedList(makeListItems(100), itemKey), virtual.Options{StickToEnd: true})
	})
	dom := testkit.RoundTripHydrate(t, app.New(mux), "/")
	if got := countRows(dom, "[data-testid=vrow]"); got != 5 {
		t.Fatalf("hydrated rows: got %d, want 5 from the start of the list", got)
	}
}

// TestVirtualListScrollToEnd covers the default mode of ScrollToEnd.
func TestVirtualListScrollToEnd(t *testing.T) {
	list := rx.NewKeyedList(makeListItems(200), itemKey)
	ctrl := virtual.NewScrollController()
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return virtual.List(ctx, list, virtual.Options{ItemHeight: 40, Overscan: 1, Height: css.Px(160), Controller: ctrl},
			func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				return h.Div(h.Data("testid", "vrow"), h.Data("key", strconv.Itoa(item.Peek().ID)))
			})
	})
	ctrl.ScrollToEnd()
	dom.Flush()
	rows := dom.QueryAll("[data-testid=vrow]")
	if key, _ := rows[len(rows)-1].Attr("data-key"); key != "199" {
		t.Fatalf("last row: got %q, want 199", key)
	}
}
