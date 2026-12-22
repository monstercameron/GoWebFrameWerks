//go:build !js || !wasm

package virtual_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

func TestMeasuredListDrawsTheFirstScreen(t *testing.T) {
	for _, n := range []int{0, 100} {
		items := make([]int, n)
		for i := range items {
			items[i] = i
		}
		list := rx.NewKeyedList(items, func(v int) int { return v })
		ctl := virtual.NewScrollController()
		opts := virtual.Options{
			Measure: true, ItemHeight: 50, Height: css.Px(100), Overscan: 1,
			Controller: ctl, ContainerItems: []h.Item{h.ID("log")},
		}
		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			return virtual.List(ctx, list, opts, func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node {
				return h.P(h.TextInt(item.Get))
			})
		})
		html := dom.HTML()
		if !strings.Contains(html, `id="log"`) {
			t.Errorf("%d rows: ContainerItems are missing: %s", n, html)
		}
		if rows := strings.Count(html, "<p"); (n == 0) != (rows == 0) || rows > 30 {
			t.Errorf("%d rows: drew %d, want only the first screen", n, rows)
		}
		ctl.ScrollToEnd()
		dom.Flush()
	}
}

func TestFixedListScrollToEnd(t *testing.T) {
	items := make([]int, 100)
	for i := range items {
		items[i] = i
	}
	list := rx.NewKeyedList(items, func(v int) int { return v })
	ctl := virtual.NewScrollController()
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return virtual.List(ctx, list, virtual.Options{ItemHeight: 50, ViewportHeight: 100, Controller: ctl},
			func(_ context.Context, item rx.Read[int], _ rx.Read[int]) h.Node { return h.P(h.TextInt(item.Get)) })
	})
	ctl.ScrollToEnd()
	dom.Flush()
	if html := dom.HTML(); !strings.Contains(html, ">99<") {
		t.Errorf("ScrollToEnd did not draw the last row: %s", html)
	}
	ctl.ScrollToTop()
	dom.Flush()
	if html := dom.HTML(); strings.Contains(html, ">99<") {
		t.Errorf("ScrollToTop left the last row drawn: %s", html)
	}
}
