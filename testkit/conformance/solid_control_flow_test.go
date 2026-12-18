//go:build !js || !wasm

package conformance_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

type todoRow struct {
	ID    int
	Title string
}

type structKey struct {
	Namespace string
	ID        int
}

func (k structKey) KeyString() string {
	return k.Namespace + ":" + strconv.Itoa(k.ID)
}

func (k structKey) String() string {
	return "fallback:" + strconv.Itoa(k.ID)
}

// Adapted from SolidJS show.spec.ts: h.If, h.IfElse, h.Unless, h.Maybe,
// branch owner cleanup on exit, and nested conditionals.
func TestSolidControlFlowShowAndMaybeConformance(t *testing.T) {
	t.Parallel()

	showOuter := rx.New(true)
	showInner := rx.New(true)
	maybePtr := rx.NewEqual(&todoRow{ID: 1, Title: "First"}, nil)

	var cleanups []string
	maybeMounts := 0

	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		return h.Div(
			h.IfElse(
				showOuter.Get,
				func(bCtx context.Context) h.Node {
					rx.OnCleanup(bCtx, func() { cleanups = append(cleanups, "outer-then") })
					return h.Div(
						h.Attr("data-testid", "outer"),
						h.Text("OuterTrue"),
						h.If(showInner.Get, func(iCtx context.Context) h.Node {
							rx.OnCleanup(iCtx, func() { cleanups = append(cleanups, "inner-then") })
							return h.Span(h.Attr("data-testid", "inner"), h.Text("InnerTrue"))
						}),
					)
				},
				func(bCtx context.Context) h.Node {
					rx.OnCleanup(bCtx, func() { cleanups = append(cleanups, "outer-else") })
					return h.Div(h.Attr("data-testid", "outer"), h.Text("OuterFalse"))
				},
			),
			h.Unless(showOuter.Get, func(_ context.Context) h.Node {
				return h.Span(h.Attr("data-testid", "unless"), h.Text("UnlessVisible"))
			}),
			h.Maybe(maybePtr.Get, func(_ context.Context, row rx.Read[todoRow]) h.Node {
				maybeMounts++
				return h.P(
					h.Attr("data-testid", "maybe"),
					h.BindText(func(tr *rx.Track) string { return row.Get(tr).Title }),
				)
			}),
		)
	})

	if dom.ByTestID("outer").Text() != "OuterTrueInnerTrue" || !dom.ByTestID("inner").Exists() {
		t.Fatalf("initial IfElse/If failed: outer=%q", dom.ByTestID("outer").Text())
	}
	if dom.ByTestID("unless").Exists() {
		t.Fatal("Unless should not render while condition is true")
	}

	// Toggle inner conditional -> inner owner cleans up while outer remains mounted.
	showInner.Set(false)
	dom.Flush()
	if dom.ByTestID("inner").Exists() {
		t.Fatal("inner should unmount when showInner=false")
	}
	if len(cleanups) != 1 || cleanups[0] != "inner-then" {
		t.Fatalf("cleanups = %v, want [inner-then]", cleanups)
	}

	// Toggle outer false -> outer-then cleans up, else + unless mount.
	showOuter.Set(false)
	dom.Flush()
	if dom.ByTestID("outer").Text() != "OuterFalse" || !dom.ByTestID("unless").Exists() {
		t.Fatalf("outer false failed: outer=%q unless=%v", dom.ByTestID("outer").Text(), dom.ByTestID("unless").Exists())
	}
	if len(cleanups) != 2 || cleanups[1] != "outer-then" {
		t.Fatalf("cleanups = %v, want [inner-then outer-then]", cleanups)
	}

	// Maybe preserves mounted DOM identity across non-nil value updates.
	maybePtr.Set(&todoRow{ID: 1, Title: "Second"})
	dom.Flush()
	if maybeMounts != 1 || dom.ByTestID("maybe").Text() != "Second" {
		t.Fatalf("Maybe remounted or stale: mounts=%d text=%q", maybeMounts, dom.ByTestID("maybe").Text())
	}
	maybePtr.Set(nil)
	dom.Flush()
	if dom.ByTestID("maybe").Exists() {
		t.Fatal("Maybe should unmount on nil")
	}
}

// Adapted from SolidJS switch.spec.ts: Switch / Case / CaseAny / Default and
// preserving active branch identity when matching branch index stays identical.
func TestSolidControlFlowSwitchConformance(t *testing.T) {
	t.Parallel()

	status := rx.New("a")
	caseAnyMounts := 0
	branchCleanups := 0

	dom := testkit.Mount(t, func(_ context.Context) h.Node {
		return h.Switch(status.Get,
			h.CaseAny([]string{"a", "b"}, func(bCtx context.Context) h.Node {
				caseAnyMounts++
				rx.OnCleanup(bCtx, func() { branchCleanups++ })
				return h.Span(
					h.Attr("data-testid", "sw"),
					h.BindText(func(tr *rx.Track) string { return "GroupAB:" + status.Get(tr) }),
				)
			}),
			h.Case("c", func(_ context.Context) h.Node {
				return h.Span(h.Attr("data-testid", "sw"), h.Text("CaseC"))
			}),
			h.Default[string](func(_ context.Context) h.Node {
				return h.Span(h.Attr("data-testid", "sw"), h.Text("Default"))
			}),
		)
	})

	if dom.ByTestID("sw").Text() != "GroupAB:a" || caseAnyMounts != 1 {
		t.Fatalf("initial Switch got %q (mounts=%d)", dom.ByTestID("sw").Text(), caseAnyMounts)
	}

	// Transition "a" -> "b" stays in the same CaseAny branch (index 0): NO redundant remount!
	status.Set("b")
	dom.Flush()
	if dom.ByTestID("sw").Text() != "GroupAB:b" || caseAnyMounts != 1 || branchCleanups != 0 {
		t.Fatalf("CaseAny transition remounted: text=%q mounts=%d cleanups=%d", dom.ByTestID("sw").Text(), caseAnyMounts, branchCleanups)
	}

	status.Set("c")
	dom.Flush()
	if dom.ByTestID("sw").Text() != "CaseC" || branchCleanups != 1 {
		t.Fatalf("CaseC got %q cleanups=%d", dom.ByTestID("sw").Text(), branchCleanups)
	}

	status.Set("unknown")
	dom.Flush()
	if dom.ByTestID("sw").Text() != "Default" {
		t.Fatalf("Default got %q", dom.ByTestID("sw").Text())
	}
}

// Adapted from SolidJS for.spec.ts: initial mount, prepend, append, middle insert,
// single/multi remove, swap, reverse, reorder, filter, replace, clear, duplicate keys,
// KeyString() custom struct keys, DOM identity preservation, and O(1) row updates.
func TestSolidControlFlowForAndKeyedListConformance(t *testing.T) {
	t.Parallel()

	t.Run("StructuralMutationsIdentityAndO1RowUpdate", func(t *testing.T) {
		list := rx.NewKeyedListEqual(
			[]todoRow{{ID: 1, Title: "1"}, {ID: 2, Title: "2"}, {ID: 3, Title: "3"}, {ID: 4, Title: "4"}},
			func(r todoRow) int { return r.ID },
			func(a, b todoRow) bool { return a == b },
		)

		rowMounts := make(map[int]int)
		rowCleanups := make(map[int]int)
		rowTextEvals := make(map[int]int)

		dom := testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Ul(
				h.For(list, func(rowCtx context.Context, item rx.Read[todoRow], idx rx.Read[int]) h.Node {
					id := item.Peek().ID
					rowMounts[id]++
					rx.OnCleanup(rowCtx, func() { rowCleanups[id]++ })
					return h.Li(
						h.Attr("data-id", strconv.Itoa(id)),
						h.BindText(func(tr *rx.Track) string {
							rowTextEvals[id]++
							r := item.Get(tr)
							return fmt.Sprintf("%d:%s@%d", r.ID, r.Title, idx.Get(tr))
						}),
					)
				}),
			)
		})

		texts := func() []string {
			els := dom.QueryAll("li")
			out := make([]string, len(els))
			for i, el := range els {
				out[i] = el.Text()
			}
			return out
		}
		assertOrder := func(want ...string) {
			t.Helper()
			got := texts()
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("list order got %v, want %v", got, want)
			}
		}

		assertOrder("1:1@0", "2:2@1", "3:3@2", "4:4@3")

		// Prepend & Append
		list.Prepend(todoRow{ID: 0, Title: "0"})
		list.Append(todoRow{ID: 5, Title: "5"})
		dom.Flush()
		assertOrder("0:0@0", "1:1@1", "2:2@2", "3:3@3", "4:4@4", "5:5@5")

		// Middle insert
		list.InsertAt(3, todoRow{ID: 99, Title: "mid"})
		dom.Flush()
		assertOrder("0:0@0", "1:1@1", "2:2@2", "99:mid@3", "3:3@4", "4:4@5", "5:5@6")

		// Swap row 1 <-> row N-2
		n := list.PeekLen()
		list.Swap(1, n-2)
		dom.Flush()
		assertOrder("0:0@0", "4:4@1", "2:2@2", "99:mid@3", "3:3@4", "1:1@5", "5:5@6")

		// Reverse
		cur := list.PeekAll()
		for l, r := 0, len(cur)-1; l < r; l, r = l+1, r-1 {
			cur[l], cur[r] = cur[r], cur[l]
		}
		list.SetAll(cur)
		dom.Flush()
		assertOrder("5:5@0", "1:1@1", "3:3@2", "99:mid@3", "2:2@4", "4:4@5", "0:0@6")

		// Single remove & multi remove (filter evens only)
		list.RemoveKey(99)
		dom.Flush()
		if rowCleanups[99] != 1 {
			t.Fatalf("expected cleanup on removed key 99, got %d", rowCleanups[99])
		}
		assertOrder("5:5@0", "1:1@1", "3:3@2", "2:2@3", "4:4@4", "0:0@5")

		var evens []todoRow
		for _, r := range list.PeekAll() {
			if r.ID%2 == 0 {
				evens = append(evens, r)
			}
		}
		list.SetAll(evens)
		dom.Flush()
		assertOrder("2:2@0", "4:4@1", "0:0@2")
		if rowCleanups[1] != 1 || rowCleanups[3] != 1 || rowCleanups[5] != 1 {
			t.Fatalf("expected cleanups for removed odd keys, got %+v", rowCleanups)
		}

		// Surviving rows (2, 4, 0) preserved their mounted DOM identity (mounted once!).
		if rowMounts[2] != 1 || rowMounts[4] != 1 || rowMounts[0] != 1 {
			t.Fatalf("surviving rows remounted: %+v", rowMounts)
		}

		// O(1) per-row update: updating key 4 must NOT re-evaluate row 2 or row 0.
		evals2Before := rowTextEvals[2]
		evals4Before := rowTextEvals[4]
		evals0Before := rowTextEvals[0]
		list.UpdateKey(4, func(r *todoRow) { r.Title = "four" })
		dom.Flush()
		assertOrder("2:2@0", "4:four@1", "0:0@2")
		if rowTextEvals[2] != evals2Before || rowTextEvals[0] != evals0Before || rowTextEvals[4] != evals4Before+1 {
			t.Fatalf("O(1) update violated: before=(%d,%d,%d) after=(%d,%d,%d)",
				evals2Before, evals4Before, evals0Before,
				rowTextEvals[2], rowTextEvals[4], rowTextEvals[0])
		}

		// Bulk replace & Clear
		list.Replace([]todoRow{{ID: 10, Title: "ten"}, {ID: 20, Title: "twenty"}})
		dom.Flush()
		assertOrder("10:ten@0", "20:twenty@1")
		list.Clear()
		dom.Flush()
		if len(dom.QueryAll("li")) != 0 {
			t.Fatalf("expected empty list after Clear, got %d items", len(dom.QueryAll("li")))
		}
	})

	t.Run("DuplicateKeyPanicAndKeyStringCustomStruct", func(t *testing.T) {
		list := rx.NewKeyedList(
			[]todoRow{{ID: 1, Title: "a"}},
			func(r todoRow) int { return r.ID },
		)
		assertPanicsErrCode(t, errcode.RXDupKey, func() {
			list.Append(todoRow{ID: 1, Title: "dup"})
		})

		// Custom struct key implementing KeyString()
		kList := rx.NewKeyedList(
			[]structKey{{Namespace: "org", ID: 7}, {Namespace: "usr", ID: 8}},
			func(k structKey) structKey { return k },
		)
		dom := testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Ul(
				h.For(kList, func(_ context.Context, item rx.Read[structKey], _ rx.Read[int]) h.Node {
					return h.Li(h.Text(h.KeyString(item.Peek())))
				}),
			)
		})
		lis := dom.QueryAll("li")
		if len(lis) != 2 || lis[0].Text() != "org:7" || lis[1].Text() != "usr:8" {
			t.Fatalf("custom KeyString() rows failed: len=%d", len(lis))
		}
	})
}

// Adapted from SolidJS errorboundary.spec.ts, suspense.spec.ts, and portal.spec.ts.
func TestSolidErrorBoundarySuspenseAndPortalConformance(t *testing.T) {
	t.Parallel()

	t.Run("ErrorBoundaryPanicsEscalationIsolationAndReset", func(t *testing.T) {
		shouldPanic := rx.New(true)
		siblingClicks := rx.New(0)
		escalateErr := rx.New(false)

		dom := testkit.Mount(t, func(_ context.Context) h.Node {
			return h.Div(
				h.ErrorBoundary(
					func(err error, reset func()) h.Node {
						return h.Div(
							h.Attr("data-testid", "eb-fallback"),
							h.Span(h.Text(err.Error())),
							h.Button(h.Text("Reset Boundary"), h.Click(func() {
								shouldPanic.Set(false)
								escalateErr.Set(false)
								reset()
							})),
						)
					},
					func(ebCtx context.Context) h.Node {
						if shouldPanic.Peek() {
							panic("render explosion")
						}
						rx.Watch(ebCtx, func(tr *rx.Track) {
							if escalateErr.Get(tr) {
								if o, ok := rx.OwnerFromContext(ebCtx); ok {
									o.ReportError(errors.New("async boundary failure"))
								}
							}
						})
						return h.Div(
							h.Attr("data-testid", "eb-healthy"),
							h.Text("Healthy Child"),
							h.Button(h.Text("Trigger Async Error"), h.Click(func() {
								escalateErr.Set(true)
							})),
						)
					},
				),
				h.ErrorBoundary(
					func(err error, _ func()) h.Node {
						return h.Text("sibling err: " + err.Error())
					},
					func(_ context.Context) h.Node {
						return h.Button(
							h.Attr("data-testid", "sibling-btn"),
							h.BindInt(siblingClicks.Get),
							h.Click(func() { siblingClicks.Update(func(v int) int { return v + 1 }) }),
						)
					},
				),
			)
		})

		// Sync panic caught while sibling boundary remains alive.
		if !dom.ByTestID("eb-fallback").Exists() || !strings.Contains(dom.ByTestID("eb-fallback").Text(), "render explosion") {
			t.Fatalf("expected sync panic fallback, got %q", dom.ByTestID("eb-fallback").Text())
		}
		dom.ByTestID("sibling-btn").Click()
		if dom.ByTestID("sibling-btn").Text() != "1" {
			t.Fatalf("sibling boundary broken: text=%q", dom.ByTestID("sibling-btn").Text())
		}

		// Reset recovers healthy UI.
		dom.ByRole("button", "Reset Boundary").Click()
		if !dom.ByTestID("eb-healthy").Exists() || dom.ByTestID("eb-fallback").Exists() {
			t.Fatal("reset() did not restore healthy ErrorBoundary child")
		}

		// Reactive ReportError escalation caught cleanly.
		dom.ByRole("button", "Trigger Async Error").Click()
		if !dom.ByTestID("eb-fallback").Exists() || !strings.Contains(dom.ByTestID("eb-fallback").Text(), "async boundary failure") {
			t.Fatalf("ReportError not caught by ErrorBoundary: %q", dom.ByTestID("eb-fallback").Text())
		}
	})

	t.Run("SuspenseMultipleConcurrentAwaits", func(t *testing.T) {
		gate1 := make(chan struct{})
		gate2 := make(chan struct{})

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			res1 := rx.NewResource(ctx, func(fctx context.Context) (string, error) {
				select {
				case <-gate1:
					return "FirstReady", nil
				case <-fctx.Done():
					return "", fctx.Err()
				}
			})
			res2 := rx.NewResource(ctx, func(fctx context.Context) (string, error) {
				select {
				case <-gate2:
					return "SecondReady", nil
				case <-fctx.Done():
					return "", fctx.Err()
				}
			})

			return h.Suspense(
				h.Span(h.Attr("data-testid", "sus-fb"), h.Text("Loading Both...")),
				func(_ context.Context) h.Node {
					return h.Div(
						h.Attr("data-testid", "sus-ok"),
						h.Await(res1, func(_ context.Context, v rx.Read[string]) h.Node {
							return h.Span(h.Attr("data-testid", "r1"), h.BindText(v.Get))
						}),
						h.Await(res2, func(_ context.Context, v rx.Read[string]) h.Node {
							return h.Span(h.Attr("data-testid", "r2"), h.BindText(v.Get))
						}),
					)
				},
			)
		})

		if !dom.ByTestID("sus-fb").Exists() {
			t.Fatal("expected Suspense fallback initially")
		}

		// Resolving only res1 must keep Suspense in fallback until res2 also resolves.
		close(gate1)
		for i := 0; i < 20; i++ {
			runtime.Gosched()
			dom.Flush()
		}
		if !dom.ByTestID("sus-fb").Exists() {
			t.Fatal("Suspense exited fallback prematurely while res2 was still pending")
		}

		close(gate2)
		for !dom.ByTestID("sus-ok").Exists() {
			runtime.Gosched()
			dom.Flush()
		}
		if dom.ByTestID("r1").Text() != "FirstReady" || dom.ByTestID("r2").Text() != "SecondReady" {
			t.Fatalf("resolved awaits = (%q, %q)", dom.ByTestID("r1").Text(), dom.ByTestID("r2").Text())
		}
	})

	t.Run("PortalContextPreservationAndCleanup", func(t *testing.T) {
		portalKey := rx.NewContextKey[string]("portal-ctx")
		showPortal := rx.New(true)
		portalCleaned := false

		renderModal := func(ctx context.Context) h.Node {
			return h.Div(
				h.Attr("data-testid", "portal-content"),
				h.Text(rx.MustUse(ctx, portalKey)),
			)
		}

		dom := testkit.Mount(t, func(ctx context.Context) h.Node {
			return h.Div(
				app.PortalSlot("dialog-slot"),
				h.If(showPortal.Get, func(bCtx context.Context) h.Node {
					pCtx := rx.Provide(bCtx, portalKey, "from-parent-scope")
					return h.Portal("#dialog-slot", func(innerCtx context.Context) h.Node {
						rx.OnCleanup(innerCtx, func() { portalCleaned = true })
						// Inherit parent owner & runtime on innerCtx while preserving pCtx DI.
						if o, ok := rx.OwnerFromContext(innerCtx); !ok || o.Disposed() {
							t.Fatal("portal innerCtx missing active rx.Owner")
						}
						return renderModal(pCtx)
					})
				}),
			)
		})

		slot := dom.QueryAll("#dialog-slot")
		if len(slot) != 1 || !strings.Contains(slot[0].Text(), "from-parent-scope") {
			t.Fatalf("portal did not preserve context into #dialog-slot: %v", slot)
		}
		showPortal.Set(false)
		dom.Flush()
		if !portalCleaned {
			t.Fatal("portal owner cleanup did not run when parent conditional unmounted")
		}
	})
}
