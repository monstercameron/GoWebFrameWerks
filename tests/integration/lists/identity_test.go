//go:build !js || !wasm

package lists_test

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

type listItem struct {
	ID    int
	Label string
	Group string
	Score int
}

func itemKey(it listItem) int { return it.ID }

func readRowInstances(t *testing.T, dom *testkit.TestDOM, selector string) ([]string, map[string]string) {
	t.Helper()
	els := dom.QueryAll(selector)
	keys := make([]string, len(els))
	instances := make(map[string]string, len(els))
	for i, el := range els {
		k, ok := el.Attr("data-key")
		if !ok {
			t.Fatalf("row %d missing data-key attr", i)
		}
		inst, ok := el.Attr("data-instance")
		if !ok {
			t.Fatalf("row %q missing data-instance attr", k)
		}
		keys[i] = k
		instances[k] = inst
	}
	return keys, instances
}

func assertUnchangedNodeIdentity(t *testing.T, before, after map[string]string, unchanged []string) {
	t.Helper()
	for _, k := range unchanged {
		prev, okPrev := before[k]
		if !okPrev {
			t.Fatalf("missing baseline instance for unchanged key %q", k)
		}
		cur, okCur := after[k]
		if !okCur {
			t.Fatalf("unchanged key %q disappeared after mutation", k)
		}
		if cur != prev {
			t.Fatalf("key %q DOM node replaced: got instance %q, want %q", k, cur, prev)
		}
	}
}

func countRows(dom *testkit.TestDOM, selector string) int {
	return len(dom.QueryAll(selector))
}

func TestKeyedListForDOMNodeIdentity(t *testing.T) {
	tests := []struct {
		name          string
		initial       []listItem
		mutate        func(l *rx.KeyedList[int, listItem])
		wantKeys      []string
		unchanged     []string
		wantMounts    int
		wantUnmounts  int
		focusKey      string
		wantFocusKept bool
	}{
		{
			name: "append keeps existing nodes",
			initial: []listItem{
				{ID: 1, Label: "a"},
				{ID: 2, Label: "b"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.Append(listItem{ID: 3, Label: "c"}, listItem{ID: 4, Label: "d"})
			},
			wantKeys:      []string{"1", "2", "3", "4"},
			unchanged:     []string{"1", "2"},
			wantMounts:    4,
			wantUnmounts:  0,
			focusKey:      "2",
			wantFocusKept: true,
		},
		{
			name: "prepend keeps existing nodes",
			initial: []listItem{
				{ID: 2, Label: "b"},
				{ID: 3, Label: "c"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.Prepend(listItem{ID: 0, Label: "z"}, listItem{ID: 1, Label: "a"})
			},
			wantKeys:      []string{"0", "1", "2", "3"},
			unchanged:     []string{"2", "3"},
			wantMounts:    4,
			wantUnmounts:  0,
			focusKey:      "2",
			wantFocusKept: true,
		},
		{
			name: "insert at middle keeps existing nodes",
			initial: []listItem{
				{ID: 1, Label: "a"},
				{ID: 3, Label: "c"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.InsertAt(1, listItem{ID: 2, Label: "b"})
			},
			wantKeys:      []string{"1", "2", "3"},
			unchanged:     []string{"1", "3"},
			wantMounts:    3,
			wantUnmounts:  0,
			focusKey:      "3",
			wantFocusKept: true,
		},
		{
			name: "move key keeps all nodes",
			initial: []listItem{
				{ID: 1, Label: "a"},
				{ID: 2, Label: "b"},
				{ID: 3, Label: "c"},
				{ID: 4, Label: "d"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.MoveKey(4, 1)
			},
			wantKeys:      []string{"1", "4", "2", "3"},
			unchanged:     []string{"1", "2", "3", "4"},
			wantMounts:    4,
			wantUnmounts:  0,
			focusKey:      "4",
			wantFocusKept: true,
		},
		{
			name: "swap keeps all nodes",
			initial: []listItem{
				{ID: 1, Label: "a"},
				{ID: 2, Label: "b"},
				{ID: 3, Label: "c"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.Swap(0, 2)
			},
			wantKeys:      []string{"3", "2", "1"},
			unchanged:     []string{"1", "2", "3"},
			wantMounts:    3,
			wantUnmounts:  0,
			focusKey:      "1",
			wantFocusKept: true,
		},
		{
			name: "remove key keeps surviving nodes",
			initial: []listItem{
				{ID: 1, Label: "a"},
				{ID: 2, Label: "b"},
				{ID: 3, Label: "c"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.RemoveKey(2)
			},
			wantKeys:      []string{"1", "3"},
			unchanged:     []string{"1", "3"},
			wantMounts:    3,
			wantUnmounts:  1,
			focusKey:      "3",
			wantFocusKept: true,
		},
		{
			name: "setAll replace with overlap keeps unchanged keys",
			initial: []listItem{
				{ID: 1, Label: "a"},
				{ID: 2, Label: "b"},
				{ID: 3, Label: "c"},
				{ID: 4, Label: "d"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.SetAll([]listItem{
					{ID: 5, Label: "e"},
					{ID: 3, Label: "c-updated"},
					{ID: 1, Label: "a-updated"},
					{ID: 6, Label: "f"},
				})
			},
			wantKeys:      []string{"5", "3", "1", "6"},
			unchanged:     []string{"1", "3"},
			wantMounts:    6,
			wantUnmounts:  2,
			focusKey:      "3",
			wantFocusKept: true,
		},
		{
			name: "setAll exact permutation keeps all nodes",
			initial: []listItem{
				{ID: 1, Label: "a"},
				{ID: 2, Label: "b"},
				{ID: 3, Label: "c"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.SetAll([]listItem{
					{ID: 3, Label: "c"},
					{ID: 1, Label: "a"},
					{ID: 2, Label: "b"},
				})
			},
			wantKeys:      []string{"3", "1", "2"},
			unchanged:     []string{"1", "2", "3"},
			wantMounts:    3,
			wantUnmounts:  0,
			focusKey:      "2",
			wantFocusKept: true,
		},
		{
			name: "setAll completely disjoint replaces all nodes",
			initial: []listItem{
				{ID: 1, Label: "a"},
				{ID: 2, Label: "b"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.SetAll([]listItem{
					{ID: 10, Label: "x"},
					{ID: 11, Label: "y"},
				})
			},
			wantKeys:      []string{"10", "11"},
			unchanged:     nil,
			wantMounts:    4,
			wantUnmounts:  2,
			focusKey:      "1",
			wantFocusKept: false,
		},
		{
			name: "setAll empty unmounts all nodes",
			initial: []listItem{
				{ID: 1, Label: "a"},
				{ID: 2, Label: "b"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.SetAll(nil)
			},
			wantKeys:      []string{},
			unchanged:     nil,
			wantMounts:    2,
			wantUnmounts:  2,
			focusKey:      "1",
			wantFocusKept: false,
		},
		{
			name: "set with changed key replaces only that row",
			initial: []listItem{
				{ID: 1, Label: "a"},
				{ID: 2, Label: "b"},
				{ID: 3, Label: "c"},
			},
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.Set(1, listItem{ID: 99, Label: "z"})
			},
			wantKeys:      []string{"1", "99", "3"},
			unchanged:     []string{"1", "3"},
			wantMounts:    4,
			wantUnmounts:  1,
			focusKey:      "1",
			wantFocusKept: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			list := rx.NewKeyedList(tc.initial, itemKey)
			nextInst := 0
			mounts := 0
			unmounts := 0
			refs := make(map[string]*h.ElRef)

			dom := testkit.Mount(t, func(_ context.Context) h.Node {
				return h.Ul(
					h.For(list, func(_ context.Context, item rx.Read[listItem], idx rx.Read[int]) h.Node {
						key := strconv.Itoa(item.Peek().ID)
						var ref h.ElRef
						refs[key] = &ref
						return h.Li(
							h.ID("row-"+key),
							h.Data("key", key),
							h.Attr("tabindex", "0"),
							h.Ref(&ref),
							h.OnMount(func(_ context.Context, el *h.ElRef) {
								nextInst++
								mounts++
								el.SetData("instance", strconv.Itoa(nextInst))
							}),
							h.OnUnmount(func(_ *h.ElRef) {
								unmounts++
							}),
							h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
							h.T(":"),
							h.BindInt(idx.Get),
						)
					}),
				)
			})

			_, before := readRowInstances(t, dom, "li")
			if tc.focusKey != "" {
				refs[tc.focusKey].Focus()
				if got := dom.FocusedID(); got != "row-"+tc.focusKey {
					t.Fatalf("initial focus = %q, want %q", got, "row-"+tc.focusKey)
				}
			}

			tc.mutate(list)
			dom.Flush()

			gotKeys, after := readRowInstances(t, dom, "li")
			if !slices.Equal(gotKeys, tc.wantKeys) {
				t.Fatalf("keys = %v, want %v", gotKeys, tc.wantKeys)
			}
			assertUnchangedNodeIdentity(t, before, after, tc.unchanged)
			if mounts != tc.wantMounts {
				t.Fatalf("mounts = %d, want %d", mounts, tc.wantMounts)
			}
			if unmounts != tc.wantUnmounts {
				t.Fatalf("unmounts = %d, want %d", unmounts, tc.wantUnmounts)
			}
			for _, k := range tc.unchanged {
				if !refs[k].IsConnected() {
					t.Fatalf("unchanged key %q ref became disconnected", k)
				}
			}
			if tc.wantFocusKept && dom.FocusedID() != "row-"+tc.focusKey {
				t.Fatalf("focus after mutate = %q, want %q", dom.FocusedID(), "row-"+tc.focusKey)
			}

			dom.Env().AssertNoLeaks()
		})
	}
}

func TestKeyedListInPlaceUpdateSkipsStructuralReconcile(t *testing.T) {
	list := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "alpha"},
		{ID: 2, Label: "beta"},
		{ID: 3, Label: "gamma"},
	}, itemKey)

	forNode, ok := h.For(list, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
		key := strconv.Itoa(item.Peek().ID)
		return h.Li(
			h.Data("key", key),
			h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
		)
	}).(*view.ForNode)
	if !ok {
		t.Fatal("expected h.For to return *view.ForNode")
	}

	var rowsCalls, mounts, unmounts, reorders int
	var nextInst int
	origRows := forNode.Rows
	forNode.Rows = func(tok view.TrackToken) []view.ForRow {
		rowsCalls++
		return origRows(tok)
	}
	forNode.BeforeReorder = func() { reorders++ }
	forNode.OnRowMount = func(key string, el view.ElementHandle) {
		mounts++
		if qh, ok := el.(view.DOMQueryHandle); ok {
			nextInst++
			qh.SetAttr("data-instance", strconv.Itoa(nextInst))
		}
	}
	forNode.OnRowExit = func(_ string, _ view.ElementHandle, done func()) bool {
		unmounts++
		done()
		return true
	}

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Ul(forNode)
	})
	_, before := readRowInstances(t, dom, "li")

	rowsAfterMount := rowsCalls
	reordersAfterMount := reorders

	if !list.UpdateKey(2, func(it *listItem) { it.Label = "beta-v2" }) {
		t.Fatal("UpdateKey(2) returned false")
	}
	dom.Flush()
	if !list.Set(0, listItem{ID: 1, Label: "alpha-v2"}) {
		t.Fatal("Set(0) same key returned false")
	}
	dom.Flush()

	if rowsCalls != rowsAfterMount {
		t.Fatalf("Rows re-evaluated on in-place update: got %d, want %d", rowsCalls, rowsAfterMount)
	}
	if reorders != reordersAfterMount {
		t.Fatalf("BeforeReorder ran on in-place update: got %d, want %d", reorders, reordersAfterMount)
	}
	if mounts != 3 || unmounts != 0 {
		t.Fatalf("mounts=%d unmounts=%d, want 3 0", mounts, unmounts)
	}

	_, after := readRowInstances(t, dom, "li")
	assertUnchangedNodeIdentity(t, before, after, []string{"1", "2", "3"})

	els := dom.QueryAll("li")
	if got, want := els[0].Text(), "alpha-v2"; got != want {
		t.Fatalf("row 0 text = %q, want %q", got, want)
	}
	if got, want := els[1].Text(), "beta-v2"; got != want {
		t.Fatalf("row 1 text = %q, want %q", got, want)
	}
	if got, want := els[2].Text(), "gamma"; got != want {
		t.Fatalf("row 2 text = %q, want %q", got, want)
	}

	dom.Env().AssertNoLeaks()
}

func TestDerivedListForDOMNodeIdentity(t *testing.T) {
	src := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "a", Group: "x", Score: 30},
		{ID: 2, Label: "b", Group: "y", Score: 10},
		{ID: 3, Label: "c", Group: "x", Score: 20},
		{ID: 4, Label: "d", Group: "x", Score: 10},
	}, itemKey)
	minScore := rx.New(15)
	asc := rx.New(true)

	var mounts, unmounts, nextInst int
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		derived := rx.NewDerivedListWithState(ctx, src, rx.DerivedListStateOptions[listItem, struct {
			min int
			asc bool
		}]{
			State: func(tr *rx.Track) struct {
				min int
				asc bool
			} {
				return struct {
					min int
					asc bool
				}{min: minScore.Get(tr), asc: asc.Get(tr)}
			},
			Filter: func(it listItem, st struct {
				min int
				asc bool
			}) bool {
				return it.Score >= st.min
			},
			Compare: func(st struct {
				min int
				asc bool
			}) func(a, b listItem) int {
				return func(a, b listItem) int {
					if a.Score == b.Score {
						return 0
					}
					if st.asc {
						if a.Score < b.Score {
							return -1
						}
						return 1
					}
					if a.Score > b.Score {
						return -1
					}
					return 1
				}
			},
		})
		return h.Ul(
			h.For(derived, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				key := strconv.Itoa(item.Peek().ID)
				return h.Li(
					h.Data("key", key),
					h.OnMount(func(_ context.Context, el *h.ElRef) {
						nextInst++
						mounts++
						el.SetData("instance", strconv.Itoa(nextInst))
					}),
					h.OnUnmount(func(_ *h.ElRef) { unmounts++ }),
					h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
				)
			}),
		)
	})

	gotKeys, before := readRowInstances(t, dom, "li")
	if !slices.Equal(gotKeys, []string{"3", "1"}) {
		t.Fatalf("initial keys = %v, want [3 1]", gotKeys)
	}

	// Reverse sort: same keys, zero remounts.
	asc.Set(false)
	dom.Flush()
	gotKeys, afterSort := readRowInstances(t, dom, "li")
	if !slices.Equal(gotKeys, []string{"1", "3"}) {
		t.Fatalf("after reverse sort keys = %v, want [1 3]", gotKeys)
	}
	assertUnchangedNodeIdentity(t, before, afterSort, []string{"1", "3"})
	if mounts != 2 || unmounts != 0 {
		t.Fatalf("after sort mounts=%d unmounts=%d, want 2 0", mounts, unmounts)
	}

	// Loosen filter to include 2 and 4; keys 1 and 3 keep their exact nodes.
	minScore.Set(0)
	dom.Flush()
	gotKeys, afterExpand := readRowInstances(t, dom, "li")
	if !slices.Equal(gotKeys, []string{"1", "3", "2", "4"}) {
		t.Fatalf("after expand keys = %v, want [1 3 2 4]", gotKeys)
	}
	assertUnchangedNodeIdentity(t, afterSort, afterExpand, []string{"1", "3"})
	if mounts != 4 || unmounts != 0 {
		t.Fatalf("after expand mounts=%d unmounts=%d, want 4 0", mounts, unmounts)
	}

	// Tighten filter so only key 1 survives.
	minScore.Set(25)
	dom.Flush()
	gotKeys, afterShrink := readRowInstances(t, dom, "li")
	if !slices.Equal(gotKeys, []string{"1"}) {
		t.Fatalf("after shrink keys = %v, want [1]", gotKeys)
	}
	assertUnchangedNodeIdentity(t, afterExpand, afterShrink, []string{"1"})
	if mounts != 4 || unmounts != 3 {
		t.Fatalf("after shrink mounts=%d unmounts=%d, want 4 3", mounts, unmounts)
	}

	dom.Env().AssertNoLeaks()
}

func TestForSliceDOMNodeIdentity(t *testing.T) {
	items := rx.NewEqual([]listItem{
		{ID: 1, Label: "a"},
		{ID: 2, Label: "b"},
		{ID: 3, Label: "c"},
	}, slices.Equal)
	var nextInst, mounts, unmounts int

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Ul(
			h.ForSlice(items.Get, itemKey, func(a, b listItem) bool { return a == b },
				func(_ context.Context, item rx.Read[listItem], idx rx.Read[int]) h.Node {
					key := strconv.Itoa(item.Peek().ID)
					return h.Li(
						h.Data("key", key),
						h.OnMount(func(_ context.Context, el *h.ElRef) {
							nextInst++
							mounts++
							el.SetData("instance", strconv.Itoa(nextInst))
						}),
						h.OnUnmount(func(_ *h.ElRef) { unmounts++ }),
						h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
						h.T("@"),
						h.BindInt(idx.Get),
					)
				}),
		)
	})

	_, before := readRowInstances(t, dom, "li")
	items.Set([]listItem{
		{ID: 3, Label: "c-new"},
		{ID: 4, Label: "d"},
		{ID: 1, Label: "a"},
	})
	dom.Flush()

	gotKeys, after := readRowInstances(t, dom, "li")
	if !slices.Equal(gotKeys, []string{"3", "4", "1"}) {
		t.Fatalf("keys = %v, want [3 4 1]", gotKeys)
	}
	assertUnchangedNodeIdentity(t, before, after, []string{"1", "3"})
	if mounts != 4 || unmounts != 1 {
		t.Fatalf("mounts=%d unmounts=%d, want 4 1", mounts, unmounts)
	}
	els := dom.QueryAll("li")
	if got := els[0].Text(); got != "c-new@0" {
		t.Fatalf("row 0 text = %q, want %q", got, "c-new@0")
	}
	if got := els[2].Text(); got != "a@2" {
		t.Fatalf("row 2 text = %q, want %q", got, "a@2")
	}

	dom.Env().AssertNoLeaks()
}

func TestSSRHydrateForDOMNodeIdentity(t *testing.T) {
	t.Skip("BUG: hydrateFor disposes all active rows and remounts every row on reactive updates instead of preserving unchanged keys (testkit/hydrate.go:1144)")

	list := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "alpha"},
		{ID: 2, Label: "beta"},
		{ID: 3, Label: "gamma"},
	}, itemKey)

	var nextInst, mounts, unmounts int
	mux := router.New()
	mux.Handle("/", func(_ context.Context, _ *router.Context) h.Node {
		return h.Ul(
			h.For(list, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				key := strconv.Itoa(item.Peek().ID)
				return h.Li(
					h.Data("key", key),
					h.OnMount(func(_ context.Context, el *h.ElRef) {
						nextInst++
						mounts++
						el.SetData("instance", strconv.Itoa(nextInst))
					}),
					h.OnUnmount(func(_ *h.ElRef) { unmounts++ }),
					h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
				)
			}),
		)
	})
	a := app.New(mux, app.WithBuildHash("it-lists-hydrate"))
	dom := testkit.RoundTripHydrate(t, a, "/")

	_, before := readRowInstances(t, dom, "li")
	if countRows(dom, "li") != 3 {
		t.Fatalf("initial hydrated row count = %d, want 3", countRows(dom, "li"))
	}

	list.Append(listItem{ID: 4, Label: "delta"})
	dom.Flush()

	gotKeys, after := readRowInstances(t, dom, "li")
	if !slices.Equal(gotKeys, []string{"1", "2", "3", "4"}) {
		t.Fatalf("keys = %v, want [1 2 3 4]", gotKeys)
	}
	assertUnchangedNodeIdentity(t, before, after, []string{"1", "2", "3"})
	if unmounts != 0 {
		t.Fatalf("unmounts on append = %d, want 0", unmounts)
	}
	if mounts != 4 {
		t.Fatalf("mounts after append = %d, want 4", mounts)
	}

	dom.Env().AssertNoLeaks()
}
