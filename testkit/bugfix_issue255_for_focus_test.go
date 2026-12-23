//go:build !js || !wasm

package testkit

import (
	"context"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestBugfixIssue255RawSetChildrenDropsFocusOnMove(t *testing.T) {
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Div(
			h.ID("list"),
			h.Div(h.ID("row-a"), h.Button(h.ID("btn-a"), h.T("A"))),
			h.Div(h.ID("row-b"), h.Button(h.ID("btn-b"), h.T("B"))),
		)
	})
	env := New(t, WithApp(app.New(mux)))
	dom := env.MountApp()

	list := dom.QueryAll("#list")[0].node
	btnA := dom.QueryAll("#btn-a")[0].node
	dom.mu.Lock()
	dom.focused = btnA
	reordered := []*domNode{list.children[1], list.children[0]}
	dom.mu.Unlock()

	dom.setChildren(list, reordered)
	if got := dom.FocusedID(); got != "" {
		t.Fatalf("FocusedID after raw setChildren move = %q, want empty (dropped focus)", got)
	}
}

func TestBugfixIssue255KeyedForSlicePreservesFocusOnReorder(t *testing.T) {
	type item struct {
		id    string
		label string
	}
	items := rx.NewEqual([]item{
		{id: "a", label: "Alpha"},
		{id: "b", label: "Beta"},
		{id: "c", label: "Gamma"},
	}, slices.Equal)

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Ul(
			h.ID("items"),
			h.ForSlice(
				items.Get,
				func(it item) string { return it.id },
				func(a, b item) bool { return a == b },
				func(_ context.Context, it rx.Read[item], _ rx.Read[int]) h.Node {
					cur := it.Peek()
					return h.Li(
						h.ID("row-"+cur.id),
						h.Button(h.ID("btn-"+cur.id), h.T(cur.label)),
					)
				},
			),
		)
	})
	env := New(t, WithApp(app.New(mux)))
	dom := env.MountApp()

	nodeHandle(dom, dom.QueryAll("#btn-a")[0].node).Focus()
	if got := dom.FocusedID(); got != "btn-a" {
		t.Fatalf("initial FocusedID = %q, want %q", got, "btn-a")
	}

	// Reorder so "a" moves to the end (index 0 -> index 2).
	items.Set([]item{
		{id: "b", label: "Beta"},
		{id: "c", label: "Gamma"},
		{id: "a", label: "Alpha"},
	})
	dom.Flush()
	if got := dom.FocusedID(); got != "btn-a" {
		t.Fatalf("FocusedID after general reorder = %q, want %q", got, "btn-a")
	}

	// 2-row swap ("a" swaps with "b").
	items.Set([]item{
		{id: "a", label: "Alpha"},
		{id: "c", label: "Gamma"},
		{id: "b", label: "Beta"},
	})
	dom.Flush()
	if got := dom.FocusedID(); got != "btn-a" {
		t.Fatalf("FocusedID after 2-row swap = %q, want %q", got, "btn-a")
	}

	// Removing the focused row must drop focus.
	items.Set([]item{
		{id: "c", label: "Gamma"},
		{id: "b", label: "Beta"},
	})
	dom.Flush()
	if got := dom.FocusedID(); got != "" {
		t.Fatalf("FocusedID after removing focused row = %q, want empty", got)
	}
}

func TestBugfixIssue255KeyedForPreservesFocusOnReorder(t *testing.T) {
	list := rx.NewKeyedList([]string{"one", "two", "three"}, func(s string) string { return s })

	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Ul(
			h.ID("items"),
			h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
				k := item.Peek()
				return h.Li(h.Button(h.ID("btn-"+k), h.T(k)))
			}),
		)
	})
	env := New(t, WithApp(app.New(mux)))
	dom := env.MountApp()

	nodeHandle(dom, dom.QueryAll("#btn-one")[0].node).Focus()
	list.SetAll([]string{"three", "two", "one"})
	dom.Flush()
	if got := dom.FocusedID(); got != "btn-one" {
		t.Fatalf("FocusedID after h.For reorder = %q, want %q", got, "btn-one")
	}
}
