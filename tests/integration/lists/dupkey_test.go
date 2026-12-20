//go:build !js || !wasm

package lists_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

type collidingKey struct {
	id    int
	label string
}

func (k collidingKey) KeyString() string { return k.label }

type unstringableKey struct {
	a, b int
}

func expectCodedPanic(t *testing.T, wantCode errcode.Code, fn func()) {
	t.Helper()
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		fn()
	}()
	if recovered == nil {
		t.Fatalf("expected panic with code %s, got nil", wantCode)
	}
	if !strings.Contains(toPanicString(recovered), string(wantCode)) {
		t.Fatalf("panic = %v, want code %s", recovered, wantCode)
	}
}

// expectNoCodedPanic asserts fn completes without panicking; production builds
// use it where dev builds expect a coded panic.
func expectNoCodedPanic(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("unexpected panic in production build: %v", r)
		}
	}()
	fn()
}

func toPanicString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case error:
		return x.Error()
	default:
		return ""
	}
}

func TestDuplicateKeyHandlingKeyedListAtomicityInDOM(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(l *rx.KeyedList[int, listItem])
	}{
		{
			name: "SetAll duplicate",
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.SetAll([]listItem{{ID: 1, Label: "x"}, {ID: 1, Label: "y"}})
			},
		},
		{
			name: "Append duplicate existing",
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.Append(listItem{ID: 2, Label: "dup"})
			},
		},
		{
			name: "Append duplicate intra-call",
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.Append(listItem{ID: 10, Label: "a"}, listItem{ID: 10, Label: "b"})
			},
		},
		{
			name: "Prepend duplicate existing",
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.Prepend(listItem{ID: 1, Label: "dup"})
			},
		},
		{
			name: "InsertAt duplicate existing",
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.InsertAt(0, listItem{ID: 2, Label: "dup"})
			},
		},
		{
			name: "Set key collision",
			mutate: func(l *rx.KeyedList[int, listItem]) {
				l.SetAt(0, listItem{ID: 2, Label: "collide"})
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			list := rx.NewKeyedList([]listItem{
				{ID: 1, Label: "one"},
				{ID: 2, Label: "two"},
			}, itemKey)

			dom := testkit.Mount(t, func(_ context.Context) h.Node {
				return h.Ul(
					h.For(list, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
						key := strconv.Itoa(item.Peek().ID)
						return h.Li(
							h.Data("key", key),
							h.Text(func(tr *rx.Track) string { return item.Get(tr).Label }),
						)
					}),
				)
			})

			if !dupKeyPanics {
				// Production dedupes instead of panicking, so the DOM must mirror
				// whatever rows the list kept and the rows must stay unique.
				expectNoCodedPanic(t, func() {
					tc.mutate(list)
				})
				dom.Flush()
				if got, want := len(dom.QueryAll("li")), list.PeekLen(); got != want {
					t.Fatalf("DOM row count after deduped dup = %d, want %d (list rows)", got, want)
				}
				dom.Env().AssertNoLeaks()
				return
			}

			expectCodedPanic(t, errcode.RXDupKey, func() {
				tc.mutate(list)
			})
			dom.Flush()

			els := dom.QueryAll("li")
			if len(els) != 2 {
				t.Fatalf("DOM row count after rejected dup = %d, want 2", len(els))
			}
			gotLabels := []string{els[0].Text(), els[1].Text()}
			wantLabels := []string{"one", "two"}
			if !slices.Equal(gotLabels, wantLabels) {
				t.Fatalf("DOM labels after rejected dup = %v, want %v", gotLabels, wantLabels)
			}

			dom.Env().AssertNoLeaks()
		})
	}
}

func TestDuplicateKeyHandlingForSlice(t *testing.T) {
	t.Run("initial mount panics on duplicate key", func(t *testing.T) {
		items := rx.NewEqual([]listItem{
			{ID: 1, Label: "a"},
			{ID: 1, Label: "b"},
		}, slices.Equal)
		if !dupKeyPanics {
			// Production: first position kept, last occurrence rendered (spec.md).
			dom := testkit.Mount(t, func(_ context.Context) h.Node {
				return h.Ul(
					h.ForSlice(items.Get, itemKey, nil, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
						return h.Li(h.T(item.Peek().Label))
					}),
				)
			})
			els := dom.QueryAll("li")
			if len(els) != 1 {
				t.Fatalf("production ForSlice rows = %d, want 1", len(els))
			}
			if got := els[0].Text(); got != "b" {
				t.Fatalf("production ForSlice row text = %q, want %q (last occurrence wins)", got, "b")
			}
			return
		}
		expectCodedPanic(t, errcode.RXDupKey, func() {
			testkit.Mount(t, func(_ context.Context) h.Node {
				return h.Ul(
					h.ForSlice(items.Get, itemKey, nil, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
						return h.Li(h.T(item.Peek().Label))
					}),
				)
			})
		})
	})

	t.Run("reactive update panics on duplicate key", func(t *testing.T) {
		items := rx.NewEqual([]listItem{
			{ID: 1, Label: "a"},
			{ID: 2, Label: "b"},
		}, slices.Equal)
		dom := testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Ul(
				h.ForSlice(items.Get, itemKey, nil, func(_ context.Context, item rx.Read[listItem], _ rx.Read[int]) h.Node {
					// Reactive text so a value replaced by an update is visible in the DOM.
					return h.Li(h.Text(func(tr *rx.Track) string { return item.Get(tr).Label }))
				}),
			)
		})
		if !dupKeyPanics {
			// Production: the update dedupes to one row whose value is the last occurrence.
			items.Set([]listItem{
				{ID: 1, Label: "a"},
				{ID: 1, Label: "dup"},
			})
			dom.Flush()
			els := dom.QueryAll("li")
			if len(els) != 1 {
				t.Fatalf("production ForSlice rows after deduped update = %d, want 1", len(els))
			}
			if got := els[0].Text(); got != "dup" {
				t.Fatalf("production ForSlice row text = %q, want %q (last occurrence wins)", got, "dup")
			}
			dom.Env().AssertNoLeaks()
			return
		}
		expectCodedPanic(t, errcode.RXDupKey, func() {
			items.Set([]listItem{
				{ID: 1, Label: "a"},
				{ID: 1, Label: "dup"},
			})
			dom.Flush()
		})
		dom.Env().AssertNoLeaks()
	})
}

func TestDuplicateKeyStringCollisionAndOwnerLeak(t *testing.T) {
	t.Run("ForNode duplicate keys leak dropped owner on dedup", func(t *testing.T) {

		type rowSpec struct {
			key   string
			label string
		}
		rowsSig := rx.NewEqual([]rowSpec{
			{key: "dup", label: "first"},
			{key: "dup", label: "second"},
		}, slices.Equal)
		disposed := make([]int, 0, 2)
		rowID := 0

		forNode := &view.ForNode{
			Rows: func(tok view.TrackToken) []view.ForRow {
				tr, _ := tok.(*rx.Track)
				cur := rowsSig.Get(tr)
				out := make([]view.ForRow, len(cur))
				for i, r := range cur {
					lbl := r.label
					out[i] = view.ForRow{
						Key: r.key,
						Render: func(rowCtx context.Context) h.Node {
							id := rowID
							rowID++
							disposed = append(disposed, 0)
							if o, ok := rx.OwnerFromContext(rowCtx); ok && o != nil {
								o.OnCleanup(func() { disposed[id]++ })
							}
							return h.Li(h.T(lbl))
						},
					}
				}
				return out
			},
		}

		dom := testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Ul(forNode)
		})

		// Deduplicate to a single "dup" row; the dropped duplicate owner must be disposed now.
		rowsSig.Set([]rowSpec{{key: "dup", label: "only"}})
		dom.Flush()

		disposedBeforeUnmount := 0
		for _, c := range disposed {
			disposedBeforeUnmount += c
		}
		if disposedBeforeUnmount != 1 {
			t.Fatalf("disposed owners after deduplicating duplicate key = %d, want 1 (counts=%v)", disposedBeforeUnmount, disposed)
		}

		dom.Env().AssertNoLeaks()
	})

	t.Run("distinct KeyedList keys with colliding KeyString leak owner on shrink", func(t *testing.T) {

		type entry struct {
			k collidingKey
		}
		list := rx.NewKeyedList([]entry{
			{k: collidingKey{id: 1, label: "same"}},
			{k: collidingKey{id: 2, label: "same"}},
		}, func(e entry) collidingKey { return e.k })

		var disposedCount int
		dom := testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Ul(
				h.For(list, func(rowCtx context.Context, item rx.Read[entry], _ rx.Read[int]) h.Node {
					if o, ok := rx.OwnerFromContext(rowCtx); ok && o != nil {
						o.OnCleanup(func() { disposedCount++ })
					}
					return h.Li(h.Int(item.Peek().k.id))
				}),
			)
		})

		list.RemoveKey(collidingKey{id: 1, label: "same"})
		dom.Flush()

		if disposedCount != 1 {
			t.Fatalf("disposedCount after removing one colliding-KeyString row = %d, want 1", disposedCount)
		}
		dom.Env().AssertNoLeaks()
	})

	t.Run("struct key without KeyString renders, keeps identity and disposes", func(t *testing.T) {
		keyOf := func(k unstringableKey) unstringableKey { return k }
		list := rx.NewKeyedList([]unstringableKey{{a: 1, b: 2}, {a: 3, b: 4}, {a: 5, b: 6}}, keyOf)

		var created int
		disposed := map[string]int{}
		dom := testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Ul(
				h.For(list, func(rowCtx context.Context, item rx.Read[unstringableKey], _ rx.Read[int]) h.Node {
					k := item.Peek()
					name := strconv.Itoa(k.a) + "-" + strconv.Itoa(k.b)
					created++
					if o, ok := rx.OwnerFromContext(rowCtx); ok && o != nil {
						o.OnCleanup(func() { disposed[name]++ })
					}
					return h.Li(h.Attr("data-key", name), h.Attr("data-instance", strconv.Itoa(created)), h.T(name))
				}),
			)
		})

		keys, before := readRowInstances(t, dom, "li")
		if want := []string{"1-2", "3-4", "5-6"}; !slices.Equal(keys, want) {
			t.Fatalf("rows = %v, want %v", keys, want)
		}

		list.MoveKey(unstringableKey{a: 5, b: 6}, 0)
		dom.Flush()
		keys, after := readRowInstances(t, dom, "li")
		if want := []string{"5-6", "1-2", "3-4"}; !slices.Equal(keys, want) {
			t.Fatalf("rows after reorder = %v, want %v", keys, want)
		}
		assertUnchangedNodeIdentity(t, before, after, []string{"1-2", "3-4", "5-6"})

		list.RemoveKey(unstringableKey{a: 1, b: 2})
		dom.Flush()
		keys, after = readRowInstances(t, dom, "li")
		if want := []string{"5-6", "3-4"}; !slices.Equal(keys, want) {
			t.Fatalf("rows after remove = %v, want %v", keys, want)
		}
		assertUnchangedNodeIdentity(t, before, after, []string{"3-4", "5-6"})
		if disposed["1-2"] != 1 || disposed["3-4"] != 0 || disposed["5-6"] != 0 {
			t.Fatalf("disposed after remove = %v, want only 1-2 once", disposed)
		}
		dom.Env().AssertNoLeaks()
	})
}
