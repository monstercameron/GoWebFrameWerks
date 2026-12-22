//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestMountedTextAfterBlockInNestedElement checks a bound text or number that
// follows a block without an element of its own, inside an element that has
// parent elements. Mounting the block shifts the child nodes, so the text must
// be found by its own marker, however deep its element is.
func TestMountedTextAfterBlockInNestedElement(t *testing.T) {
	block := func(on *rx.Signal[bool]) h.Node {
		return h.Key(on.Get, func(_ context.Context, v bool) h.Node {
			if v {
				return h.P(h.T("new"))
			}
			return h.Fragment(h.P(h.T("old")), h.P(h.T("more")))
		})
	}
	wrap := map[string]func(h.Node) h.Node{
		"top":        func(n h.Node) h.Node { return n },
		"siblings":   func(n h.Node) h.Node { return h.Main(h.H1(h.T("title")), n, h.Footer()) },
		"only child": func(n h.Node) h.Node { return h.Main(n) },
		"deep": func(n h.Node) h.Node {
			return h.Main(h.Hr(), h.Div(h.Hr(), h.Div(h.Hr(), n)))
		},
		"list row": func(n h.Node) h.Node {
			rows := rx.NewKeyedList([]string{"a"}, func(s string) string { return s })
			return h.Main(h.Hr(), h.Ul(h.For(rows, func(context.Context, rx.Read[string], rx.Read[int]) h.Node {
				return h.Li(h.Hr(), n)
			})))
		},
	}
	for name, outer := range wrap {
		for _, bridge := range []bool{false, true} {
			d := newFakeDOM(t)
			if bridge {
				d.installDOMBridge()
			}
			ctx, owner, rt := newTestWasmRuntime(t, &App{})
			on, count, text := rx.New(false), rx.New(0), rx.New("")
			root := d.makeDiv("app")
			_, _ = mountRootNode(ctx, rt, root, outer(h.Section(h.ID("s"), block(on), h.TextInt(count.Get), h.Text(text.Get))))

			section := root.Call("querySelector", "#s")
			check := func(step, want string) {
				t.Helper()
				if got := section.Get("textContent").String(); got != want {
					t.Errorf("%s, bridge %v, %s: got text %q, want %q", name, bridge, step, got, want)
				}
			}
			check("mounted", "oldmore0")
			count.Set(7)
			check("number set", "oldmore7")
			text.Set("x")
			check("text set", "oldmore7x")
			on.Set(true)
			count.Set(8)
			check("block and number set", "new8x")
			owner.Dispose()
		}
	}
}

// TestMountedTextAfterEmptyText checks bound text that follows a bound text with
// an empty first value. The empty one has no text node; filling it adds one, and
// the later text must still be found.
func TestMountedTextAfterEmptyText(t *testing.T) {
	for _, bridge := range []bool{false, true} {
		d := newFakeDOM(t)
		if bridge {
			d.installDOMBridge()
		}
		ctx, owner, rt := newTestWasmRuntime(t, &App{})
		first, second, count := rx.New(""), rx.New(""), rx.New(0)
		root := d.makeDiv("app")
		_, _ = mountRootNode(ctx, rt, root, h.Main(h.Hr(),
			h.P(h.Text(first.Get), h.TextInt(count.Get), h.Text(second.Get)), h.Hr()))
		first.Set("a")
		count.Set(7)
		second.Set("b")
		if got, want := root.Get("textContent").String(), "a7b"; got != want {
			t.Errorf("bridge %v: got text %q, want %q", bridge, got, want)
		}
		owner.Dispose()
	}
}
