//go:build !js || !wasm

package lists_test

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestDerivedListFilterAndSortWithDeps(t *testing.T) {
	src := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "alpha", Group: "a", Score: 30},
		{ID: 2, Label: "apricot", Group: "a", Score: 10},
		{ID: 3, Label: "banana", Group: "b", Score: 20},
		{ID: 4, Label: "avocado", Group: "a", Score: 25},
		{ID: 5, Label: "berry", Group: "b", Score: 40},
	}, itemKey)

	query := rx.New("")
	sortDesc := rx.New(false)
	var nextInst, mounts, unmounts int

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[listItem]{
			Deps: func(tr *rx.Track) {
				query.Get(tr)
				sortDesc.Get(tr)
			},
			Filter: func(it listItem) bool {
				q := strings.ToLower(strings.TrimSpace(query.Peek()))
				return q == "" || strings.Contains(strings.ToLower(it.Label), q)
			},
			Compare: func(a, b listItem) int {
				if sortDesc.Peek() {
					return cmp.Compare(b.Score, a.Score)
				}
				return cmp.Compare(a.Score, b.Score)
			},
		})

		return h.Div(
			h.Input(h.Attr("data-testid", "search"), h.Type("text"), h.BindValue(query)),
			h.Button(h.Attr("data-testid", "toggle-sort"), h.T("Sort"), h.Click(func() {
				sortDesc.Update(func(b bool) bool { return !b })
			})),
			h.Ul(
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
			),
		)
	})

	user := testkit.NewUser(dom.Env())

	// Initial ascending score order: 2(10), 3(20), 4(25), 1(30), 5(40).
	gotKeys, initial := readRowInstances(t, dom, "li")
	if want := []string{"2", "3", "4", "1", "5"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("initial keys = %v, want %v", gotKeys, want)
	}

	// Type "a" -> matches alpha(1), apricot(2), banana(3), avocado(4); drops berry(5).
	user.Type(dom.ByTestID("search"), "a")
	gotKeys, afterSearchA := readRowInstances(t, dom, "li")
	if want := []string{"2", "3", "4", "1"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after search 'a' keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, initial, afterSearchA, []string{"1", "2", "3", "4"})
	if unmounts != 1 || mounts != 5 {
		t.Fatalf("after search 'a' mounts=%d unmounts=%d, want 5 1", mounts, unmounts)
	}

	// Toggle sort descending -> 1(30), 4(25), 3(20), 2(10); zero remounts.
	user.Click(dom.ByTestID("toggle-sort"))
	gotKeys, afterSort := readRowInstances(t, dom, "li")
	if want := []string{"1", "4", "3", "2"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after sort desc keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, afterSearchA, afterSort, []string{"1", "2", "3", "4"})
	if unmounts != 1 || mounts != 5 {
		t.Fatalf("after sort desc mounts=%d unmounts=%d, want 5 1", mounts, unmounts)
	}

	// Clear search -> berry(5) re-enters at the top (score 40); 1..4 preserve identity.
	user.Clear(dom.ByTestID("search"))
	gotKeys, afterClear := readRowInstances(t, dom, "li")
	if want := []string{"5", "1", "4", "3", "2"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after clear keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, afterSort, afterClear, []string{"1", "2", "3", "4"})
	if mounts != 6 || unmounts != 1 {
		t.Fatalf("after clear mounts=%d unmounts=%d, want 6 1", mounts, unmounts)
	}

	dom.Env().AssertNoLeaks()
}

func TestDerivedListWithStateAndNilComparator(t *testing.T) {
	type viewState struct {
		group string
		mode  string // "none", "asc", "desc"
	}

	src := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "one", Group: "g1", Score: 30},
		{ID: 2, Label: "two", Group: "g2", Score: 10},
		{ID: 3, Label: "three", Group: "g1", Score: 10},
		{ID: 4, Label: "four", Group: "g1", Score: 20},
	}, itemKey)

	groupSig := rx.New("g1")
	modeSig := rx.New("asc")
	var nextInst int

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		derived := rx.NewDerivedListWithState(ctx, src, rx.DerivedListStateOptions[listItem, viewState]{
			State: func(tr *rx.Track) viewState {
				return viewState{group: groupSig.Get(tr), mode: modeSig.Get(tr)}
			},
			Filter: func(it listItem, st viewState) bool {
				return st.group == "" || it.Group == st.group
			},
			Compare: func(st viewState) func(a, b listItem) int {
				switch st.mode {
				case "asc":
					return func(a, b listItem) int { return cmp.Compare(a.Score, b.Score) }
				case "desc":
					return func(a, b listItem) int { return cmp.Compare(b.Score, a.Score) }
				default:
					return nil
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
						el.SetData("instance", strconv.Itoa(nextInst))
					}),
					h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
				)
			}),
		)
	})

	// Initial: group g1 sorted asc -> 3(10), 4(20), 1(30).
	gotKeys, before := readRowInstances(t, dom, "li")
	if want := []string{"3", "4", "1"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("initial keys = %v, want %v", gotKeys, want)
	}

	// Switch to nil comparator -> restores source order [1, 3, 4] keeping all DOM nodes.
	modeSig.Set("none")
	dom.Flush()
	gotKeys, afterNone := readRowInstances(t, dom, "li")
	if want := []string{"1", "3", "4"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("nil comparator keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, before, afterNone, []string{"1", "3", "4"})

	// Clear group filter while unsorted -> source order [1, 2, 3, 4].
	groupSig.Set("")
	dom.Flush()
	gotKeys, afterAll := readRowInstances(t, dom, "li")
	if want := []string{"1", "2", "3", "4"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("all unsorted keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, afterNone, afterAll, []string{"1", "3", "4"})

	// Switch to desc sort -> stable order [1(30), 4(20), 2(10), 3(10)].
	modeSig.Set("desc")
	dom.Flush()
	gotKeys, afterDesc := readRowInstances(t, dom, "li")
	if want := []string{"1", "4", "2", "3"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("desc keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, afterAll, afterDesc, []string{"1", "2", "3", "4"})

	dom.Env().AssertNoLeaks()
}

func TestDerivedListSourceMutationEntersLeavesAndMoves(t *testing.T) {
	src := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "a", Score: 10},
		{ID: 2, Label: "b", Score: 30},
		{ID: 3, Label: "c", Score: 50},
		{ID: 4, Label: "d", Score: 5}, // filtered out initially
	}, itemKey)

	var nextInst int
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[listItem]{
			Filter:  func(it listItem) bool { return it.Score >= 10 },
			Compare: func(a, b listItem) int { return cmp.Compare(a.Score, b.Score) },
		})
		return h.Ul(
			h.For(derived, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				key := strconv.Itoa(item.Peek().ID)
				return h.Li(
					h.Data("key", key),
					h.OnMount(func(_ context.Context, el *h.ElRef) {
						nextInst++
						el.SetData("instance", strconv.Itoa(nextInst))
					}),
					h.BindText(func(tr *rx.Track) string {
						it := item.Get(tr)
						return it.Label + ":" + strconv.Itoa(it.Score)
					}),
				)
			}),
		)
	})

	_, before := readRowInstances(t, dom, "li")

	// Row 4 enters filter at middle position (score 20).
	src.UpdateKey(4, func(it *listItem) { it.Score = 20 })
	dom.Flush()
	gotKeys, afterEnter := readRowInstances(t, dom, "li")
	if want := []string{"1", "4", "2", "3"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after enter keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, before, afterEnter, []string{"1", "2", "3"})

	// Row 1 jumps past row 3 (score 100); all 4 nodes preserved.
	src.UpdateKey(1, func(it *listItem) { it.Score = 100 })
	dom.Flush()
	gotKeys, afterMove := readRowInstances(t, dom, "li")
	if want := []string{"4", "2", "3", "1"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after move keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, afterEnter, afterMove, []string{"1", "2", "3", "4"})

	// Row 2 drops below filter threshold; 1, 3, 4 preserved.
	src.UpdateKey(2, func(it *listItem) { it.Score = 1 })
	dom.Flush()
	gotKeys, afterLeave := readRowInstances(t, dom, "li")
	if want := []string{"4", "3", "1"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after leave keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, afterMove, afterLeave, []string{"1", "3", "4"})

	// Row 3 label updates in place without changing sort position or node identity.
	src.UpdateKey(3, func(it *listItem) { it.Label = "c-edited" })
	dom.Flush()
	_, afterText := readRowInstances(t, dom, "li")
	assertUnchangedNodeIdentity(t, afterLeave, afterText, []string{"1", "3", "4"})
	if got := dom.QueryAll("li")[1].Text(); got != "c-edited:50" {
		t.Fatalf("row 3 text = %q, want %q", got, "c-edited:50")
	}

	dom.Env().AssertNoLeaks()
}

func TestChainedDerivedLists(t *testing.T) {
	src := rx.NewKeyedList([]listItem{
		{ID: 1, Label: "a", Group: "x", Score: 50},
		{ID: 2, Label: "b", Group: "y", Score: 20},
		{ID: 3, Label: "c", Group: "x", Score: 10},
		{ID: 4, Label: "d", Group: "x", Score: 30},
	}, itemKey)

	activeGroup := rx.New("x")
	desc := rx.New(false)
	var nextInst int

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		filtered := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[listItem]{
			Deps: func(tr *rx.Track) { activeGroup.Get(tr) },
			Filter: func(it listItem) bool {
				return it.Group == activeGroup.Peek()
			},
		})
		sorted := rx.NewDerivedList(ctx, filtered, rx.DerivedListOptions[listItem]{
			Deps: func(tr *rx.Track) { desc.Get(tr) },
			Compare: func(a, b listItem) int {
				if desc.Peek() {
					return cmp.Compare(b.Score, a.Score)
				}
				return cmp.Compare(a.Score, b.Score)
			},
		})
		return h.Ul(
			h.For(sorted, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
				key := strconv.Itoa(item.Peek().ID)
				return h.Li(
					h.Data("key", key),
					h.OnMount(func(_ context.Context, el *h.ElRef) {
						nextInst++
						el.SetData("instance", strconv.Itoa(nextInst))
					}),
					h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
				)
			}),
		)
	})

	gotKeys, before := readRowInstances(t, dom, "li")
	if want := []string{"3", "4", "1"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("initial keys = %v, want %v", gotKeys, want)
	}

	desc.Set(true)
	dom.Flush()
	gotKeys, afterSort := readRowInstances(t, dom, "li")
	if want := []string{"1", "4", "3"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after desc keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, before, afterSort, []string{"1", "3", "4"})

	// Append into active group and verify it flows through both stages into DOM.
	src.Append(listItem{ID: 5, Label: "e", Group: "x", Score: 40})
	dom.Flush()
	gotKeys, afterAppend := readRowInstances(t, dom, "li")
	if want := []string{"1", "5", "4", "3"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after append keys = %v, want %v", gotKeys, want)
	}
	assertUnchangedNodeIdentity(t, afterSort, afterAppend, []string{"1", "3", "4"})

	// Switch group to "y" -> only key 2 remains.
	activeGroup.Set("y")
	dom.Flush()
	gotKeys, _ = readRowInstances(t, dom, "li")
	if want := []string{"2"}; !slices.Equal(gotKeys, want) {
		t.Fatalf("after group switch keys = %v, want %v", gotKeys, want)
	}

	dom.Env().AssertNoLeaks()
}

func TestDerivedListThrottleWithSynctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := rx.NewKeyedList([]listItem{
			{ID: 1, Label: "a", Score: 10},
			{ID: 2, Label: "b", Score: 20},
			{ID: 3, Label: "c", Score: 30},
		}, itemKey)
		minScore := rx.New(0)
		var rebuilds atomic.Int64

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			derived := rx.NewDerivedList(ctx, src, rx.DerivedListOptions[listItem]{
				Deps:     func(tr *rx.Track) { minScore.Get(tr) },
				Filter:   func(it listItem) bool { return it.Score >= minScore.Peek() },
				Compare:  func(a, b listItem) int { return cmp.Compare(a.Score, b.Score) },
				Throttle: 100 * time.Millisecond,
				OnRebuild: func(_ rx.RebuildStats) {
					rebuilds.Add(1)
				},
			})
			return h.Ul(
				h.For(derived, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
					return h.Li(
						h.Data("key", strconv.Itoa(item.Peek().ID)),
						h.BindText(func(tr *rx.Track) string { return item.Get(tr).Label }),
					)
				}),
			)
		})

		if got := rebuilds.Load(); got != 1 {
			t.Fatalf("initial rebuilds = %d, want 1", got)
		}

		// Leading+trailing throttle: first mutation fires immediately on the leading edge,
		// subsequent mutations during the cooldown coalesce into one trailing-edge flush.
		src.Append(listItem{ID: 4, Label: "d", Score: 40})
		dom.Flush()
		if got := rebuilds.Load(); got != 2 {
			t.Fatalf("rebuilds after leading-edge mutation = %d, want 2", got)
		}
		if got := countRows(dom, "li"); got != 4 {
			t.Fatalf("rows after leading-edge mutation = %d, want 4", got)
		}

		src.Append(listItem{ID: 5, Label: "e", Score: 50})
		src.RemoveKey(1)
		dom.Flush()
		if got := rebuilds.Load(); got != 2 {
			t.Fatalf("rebuilds before trailing edge elapsed = %d, want 2", got)
		}
		if got := countRows(dom, "li"); got != 4 {
			t.Fatalf("rows before trailing edge elapsed = %d, want 4", got)
		}

		// Inside the synctest bubble this time.Sleep advances the fake clock by 100ms; no wall time passes.
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		dom.Flush()

		if got := rebuilds.Load(); got != 3 {
			t.Fatalf("rebuilds after trailing coalesced flush = %d, want 3", got)
		}
		els := dom.QueryAll("li")
		gotKeys := make([]string, len(els))
		for i, el := range els {
			gotKeys[i], _ = el.Attr("data-key")
		}
		if want := []string{"2", "3", "4", "5"}; !slices.Equal(gotKeys, want) {
			t.Fatalf("keys after trailing flush = %v, want %v", gotKeys, want)
		}

		// Queue another source mutation during cooldown, then change Deps: Deps bypasses throttle immediately.
		src.Append(listItem{ID: 6, Label: "f", Score: 60})
		dom.Flush()
		if got := rebuilds.Load(); got != 3 {
			t.Fatalf("rebuilds while cooling down = %d, want 3", got)
		}
		minScore.Set(45)
		dom.Flush()

		els = dom.QueryAll("li")
		if len(els) != 2 {
			t.Fatalf("rows after immediate Deps change = %d, want 2 (keys 5,6)", len(els))
		}
		gotOrder := []string{els[0].Text(), els[1].Text()}
		if want := []string{"e", "f"}; !slices.Equal(gotOrder, want) {
			t.Fatalf("labels after Deps change = %v, want %v", gotOrder, want)
		}
		if got := rebuilds.Load(); got != 4 {
			t.Fatalf("rebuilds after Deps bypass = %d, want 4", got)
		}

		// Advances the synctest fake clock by 150ms (no wall time) past the throttle window.
		time.Sleep(150 * time.Millisecond)
		synctest.Wait()
		dom.Flush()
		if got := rebuilds.Load(); got != 4 {
			t.Fatalf("rebuilds after cancelled throttle window = %d, want 4", got)
		}

		dom.Env().AssertNoLeaks()
	})
}
