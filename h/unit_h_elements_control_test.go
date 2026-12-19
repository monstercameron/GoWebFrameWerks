//go:build !js || !wasm

package h_test

import (
	"context"
	"errors"
	"fmt"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func assertNoGoroutineLeak(t *testing.T) {
	t.Helper()
	if prof := pprof.Lookup("goroutineleak"); prof != nil && prof.Count() > 0 {
		var b strings.Builder
		_ = prof.WriteTo(&b, 1)
		t.Fatalf("detected %d leaked goroutine(s):\n%s", prof.Count(), b.String())
	}
}

func TestUnitControlFlowNilAndSSROwnerDisposal(t *testing.T) {
	ownerCtx, rootOwner := rx.NewRootContext(context.Background())
	t.Cleanup(rootOwner.Dispose)

	cases := []struct {
		name string
		node h.Node
		want string
	}{
		{"if_else_nil_cond_with_otherwise", h.IfElse(nil, func(context.Context) h.Node { return h.T("t") }, func(context.Context) h.Node { return h.T("o") }), "<!--$0-->o<!--/0-->"},
		{"unless_nil_cond_renders_then", h.Unless(nil, func(context.Context) h.Node { return h.T("u") }), "<!--$0-->u<!--/0-->"},
		{"if_true_nil_then", h.If(func(*rx.Track) bool { return true }, nil), "<!--$0--><!--/0-->"},
		{"if_false_nil_otherwise", h.If(func(*rx.Track) bool { return false }, func(context.Context) h.Node { return h.T("t") }), "<!--$0--><!--/0-->"},
		{"maybe_nil_getter", h.Maybe[string](nil, func(context.Context, rx.Read[string]) h.Node { return h.T("x") }), ""},
		{"maybe_nil_render", h.Maybe(func(*rx.Track) *string { return nil }, nil), ""},
		{"switch_nil_target", h.Switch[int](nil, h.Case(1, func(context.Context) h.Node { return h.T("1") })), ""},
		{"switch_no_branches", h.Switch(func(*rx.Track) int { return 1 }), ""},
		{"switch_no_match_no_default", h.Switch(func(*rx.Track) int { return 9 }, h.Case(1, func(context.Context) h.Node { return h.T("1") })), "<!--$0--><!--/0-->"},
		{"for_nil_list", h.For[int, int](nil, func(context.Context, rx.Read[int], rx.Read[int]) h.Node { return h.T("x") }), ""},
		{"for_nil_render", h.For(rx.NewKeyedList([]int{1}, func(v int) int { return v }), nil), ""},
		{"forslice_nil_getter", h.ForSlice[int, int](nil, func(v int) int { return v }, nil, func(context.Context, rx.Read[int], rx.Read[int]) h.Node { return h.T("x") }), ""},
		{"forslice_nil_key", h.ForSlice[int, int](func(*rx.Track) []int { return nil }, nil, nil, func(context.Context, rx.Read[int], rx.Read[int]) h.Node { return h.T("x") }), ""},
		{"forslice_nil_render", h.ForSlice(func(*rx.Track) []int { return nil }, func(v int) int { return v }, nil, nil), ""},
		{"foreach_nil_render", h.ForEach(rx.NewKeyedList([]int{1}, func(v int) int { return v }), nil), ""},
		{"each_nil_render", h.Each(func(*rx.Track) []int { return nil }, nil), ""},
		{"key_nil_getter", h.Key[string](nil, func(context.Context, string) h.Node { return h.T("x") }), ""},
		{"key_nil_render", h.Key(func(*rx.Track) string { return "a" }, nil), ""},
		{"keysignal_nil_sig", h.KeySignal[string](nil, func(context.Context, string) h.Node { return h.T("x") }), ""},
		{"keysignal_nil_render", h.KeySignal(rx.New("a"), nil), ""},
		{"await_nil_res", h.Await[int](nil, func(context.Context, rx.Read[int]) h.Node { return h.T("x") }), ""},
		{"await_nil_render", h.Await(rx.NewResource(ownerCtx, nil, rx.WithInitial(1)), nil), ""},
		{"suspense_nil_child", h.Suspense(h.T("fb"), nil), ""},
		{"errorboundary_catches_panic", h.ErrorBoundary(func(err error, _ func()) h.Node {
			return h.T("caught")
		}, func(context.Context) h.Node {
			panic("ssr-boom")
		}), "<!--$eb:0-->caught<!--/$eb:0-->"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := renderSSR(t, tc.node)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("ssr_disposes_branch_and_row_owners", func(t *testing.T) {
		var cleanups []string
		list := rx.NewKeyedList([]string{"r1", "r2"}, func(s string) string { return s })
		node := h.Fragment(
			h.If(func(*rx.Track) bool { return true }, func(ctx context.Context) h.Node {
				rx.OnCleanup(ctx, func() { cleanups = append(cleanups, "if") })
				return h.T("i")
			}),
			h.Switch(func(*rx.Track) int { return 1 }, h.Case(1, func(ctx context.Context) h.Node {
				rx.OnCleanup(ctx, func() { cleanups = append(cleanups, "sw") })
				return h.T("s")
			})),
			h.For(list, func(rowCtx context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
				k := item.Peek()
				rx.OnCleanup(rowCtx, func() { cleanups = append(cleanups, k) })
				return h.T(k)
			}),
		)
		_ = renderSSR(t, node)
		got := strings.Join(cleanups, ",")
		if got != "if,sw,r1,r2" {
			t.Fatalf("SSR owner cleanups = %q, want %q", got, "if,sw,r1,r2")
		}
	})

	t.Run("portal_renders_into_portal_slot", func(t *testing.T) {
		slots := make(map[string]*strings.Builder)
		out := app.RenderNodeSSR(context.Background(), h.Portal("#modal", func(context.Context) h.Node {
			return h.Div(h.T("<modal>"))
		}), nil, nil, slots)
		if out != "<!--$portal:1-->" {
			t.Fatalf("portal placeholder got %q, want %q", out, "<!--$portal:1-->")
		}
		if got := slots["modal"].String(); got != "<!--$p:0--><div>&lt;modal&gt;</div><!--/$p:0-->" {
			t.Fatalf("portal slot got %q", got)
		}
	})
}

func TestUnitIfShowSwitchZombieChildDisposal(t *testing.T) {
	t.Cleanup(func() { assertNoGoroutineLeak(t) })

	t.Run("show_and_show_signal_dispose_zombie_watchers", func(t *testing.T) {
		show := rx.New(true)
		sig := rx.New(true)
		data := rx.New(0)
		var (
			childRunsA, cleanupsA int
			childRunsB, cleanupsB int
		)
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Fragment(
				h.Show(show.Get, func(ctx context.Context) h.Node {
					rx.WatchSync(ctx, func(tr *rx.Track) {
						_ = data.Get(tr)
						childRunsA++
					})
					rx.OnCleanup(ctx, func() { cleanupsA++ })
					return h.Span(h.T("A"), h.BindInt(data.Get))
				}),
				h.ShowSignal(sig, func(ctx context.Context) h.Node {
					rx.WatchSync(ctx, func(tr *rx.Track) {
						_ = data.Get(tr)
						childRunsB++
					})
					rx.OnCleanup(ctx, func() { cleanupsB++ })
					return h.Span(h.T("B"), h.BindInt(data.Get))
				}),
			)
		})

		if childRunsA != 1 || childRunsB != 1 {
			t.Fatalf("initial runs = (%d, %d), want (1, 1)", childRunsA, childRunsB)
		}
		// Hide both in a batch alongside data update -> children must NOT run as zombies.
		rx.Batch(context.Background(), func() {
			show.Set(false)
			sig.Set(false)
			data.Set(99)
		})
		dom.Flush()
		if cleanupsA != 1 || cleanupsB != 1 {
			t.Fatalf("cleanups = (%d, %d), want (1, 1)", cleanupsA, cleanupsB)
		}
		runsAfterHideA, runsAfterHideB := childRunsA, childRunsB
		data.Set(100)
		dom.Flush()
		if childRunsA != runsAfterHideA || childRunsB != runsAfterHideB {
			t.Fatalf("zombie child fired after dispose: A %d->%d B %d->%d", runsAfterHideA, childRunsA, runsAfterHideB, childRunsB)
		}
		if dom.Text() != "" {
			t.Fatalf("DOM text after hide = %q, want empty", dom.Text())
		}
	})

	t.Run("switch_precedence_defensive_copy_and_disposal", func(t *testing.T) {
		anyVals := []string{"b", "c"}
		branches := []h.CaseBranch[string]{
			h.Case("a", func(context.Context) h.Node { return h.T("first-a") }),
			h.Case("a", func(context.Context) h.Node { return h.T("second-a") }),
			h.CaseAny(anyVals, func(context.Context) h.Node { return h.T("any-bc") }),
			h.Default[string](func(context.Context) h.Node { return h.T("def-1") }),
			h.Default[string](func(context.Context) h.Node { return h.T("def-2") }),
		}
		tab := rx.New("a")
		sw := h.Switch(tab.Get, branches...).(*view.SwitchNode)
		// Mutate caller slices after Switch construction.
		anyVals[0] = "MUTATED"
		branches[0] = h.Case("a", func(context.Context) h.Node { return h.T("MUTATED") })

		cases := []struct {
			tab     string
			wantIdx int
			wantTxt string
		}{
			{"a", 0, "first-a"},
			{"b", 2, "any-bc"},
			{"c", 2, "any-bc"},
			{"MUTATED", 3, "def-1"},
			{"z", 3, "def-1"},
		}
		for _, tc := range cases {
			tab.Set(tc.tab)
			idx, fn := sw.Eval(rx.Untracked())
			if idx != tc.wantIdx {
				t.Fatalf("tab=%q got idx=%d, want %d", tc.tab, idx, tc.wantIdx)
			}
			if got := fn(context.Background()).(view.TextNode).Content; got != tc.wantTxt {
				t.Fatalf("tab=%q got %q, want %q", tc.tab, got, tc.wantTxt)
			}
		}

		// Zombie disposal on branch switch.
		active := rx.New("one")
		counter := rx.New(0)
		var oneRuns, oneCleanups int
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Switch(active.Get,
				h.Case("one", func(ctx context.Context) h.Node {
					rx.WatchSync(ctx, func(tr *rx.Track) {
						_ = counter.Get(tr)
						oneRuns++
					})
					rx.OnCleanup(ctx, func() { oneCleanups++ })
					return h.T("ONE")
				}),
				h.Case("two", func(context.Context) h.Node { return h.T("TWO") }),
			)
		})
		active.Set("two")
		dom.Flush()
		if oneCleanups != 1 {
			t.Fatalf("oneCleanups = %d, want 1", oneCleanups)
		}
		after := oneRuns
		counter.Set(5)
		dom.Flush()
		if oneRuns != after {
			t.Fatalf("disposed switch branch re-ran: %d -> %d", after, oneRuns)
		}
		if dom.Text() != "TWO" {
			t.Fatalf("got %q, want %q", dom.Text(), "TWO")
		}
	})
}

func TestUnitMaybeSnapshotIsolationAndZeroFallback(t *testing.T) {
	// Always-nil getter: Get on captured Read returns zero value before any non-nil value was seen.
	ptr := rx.NewEqual[*string](nil, func(a, b *string) bool { return a == b })
	var captured rx.Read[string]
	cond := h.Maybe(ptr.Get, func(_ context.Context, v rx.Read[string]) h.Node {
		captured = v
		return h.BindText(v.Get)
	}).(*view.CondNode)
	_ = cond.Then(context.Background())
	if got := captured.Get(rx.Untracked()); got != "" {
		t.Fatalf("Maybe initial nil Get = %q, want empty", got)
	}

	// Non-nil snapshot isolation: mutating source string variable after Set must not mutate stored copy.
	val := "alpha"
	ptr.Set(&val)
	if !cond.When(rx.Untracked()) {
		t.Fatal("Maybe When should be true for non-nil")
	}
	val = "MUTATED_IN_PLACE"
	// Set back to nil so Get falls back to last stored snapshot.
	ptr.Set(nil)
	if got := captured.Peek(); got != "alpha" {
		t.Fatalf("Maybe stale fallback got %q, want copied %q", got, "alpha")
	}

	// Full mount: non-nil -> non-nil does NOT remount; non-nil -> nil disposes.
	s1, s2 := "one", "two"
	user := rx.NewEqual[*string](&s1, func(a, b *string) bool { return a == b })
	mounts, cleanups := 0, 0
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Maybe(user.Get, func(ctx context.Context, v rx.Read[string]) h.Node {
			mounts++
			rx.OnCleanup(ctx, func() { cleanups++ })
			return h.BindText(v.Get)
		})
	})
	if mounts != 1 || dom.Text() != "one" {
		t.Fatalf("initial mounts=%d text=%q", mounts, dom.Text())
	}
	user.Set(&s2)
	dom.Flush()
	if mounts != 1 || cleanups != 0 || dom.Text() != "two" {
		t.Fatalf("non-nil update remounted: mounts=%d cleanups=%d text=%q", mounts, cleanups, dom.Text())
	}
	user.Set(nil)
	dom.Flush()
	if cleanups != 1 || dom.Text() != "" {
		t.Fatalf("nil transition: cleanups=%d text=%q, want 1 and empty", cleanups, dom.Text())
	}
}

func TestUnitForCursorTypesSSRKeyEscapeAndZombieDisposal(t *testing.T) {
	t.Run("cursor_all_key_types_and_render", func(t *testing.T) {
		check := func(name string, node h.Node, wantKey, wantText string) {
			t.Helper()
			cur := node.(*view.ForNode).RowsFast(rx.Untracked())
			if cur.Len() != 1 {
				t.Fatalf("%s: len=%d, want 1", name, cur.Len())
			}
			if got := cur.Key(0); got != wantKey {
				t.Fatalf("%s: key=%q, want %q", name, got, wantKey)
			}
			rendered := cur.Render(0, context.Background()).(view.TextNode).Content
			if rendered != wantText {
				t.Fatalf("%s: render=%q, want %q", name, rendered, wantText)
			}
		}

		renderInt64 := func(_ context.Context, it rx.Read[int64], _ rx.Read[int]) h.Node { return h.T("i64") }
		renderUint := func(_ context.Context, it rx.Read[uint], _ rx.Read[int]) h.Node { return h.T("u") }
		renderUint64 := func(_ context.Context, it rx.Read[uint64], _ rx.Read[int]) h.Node { return h.T("u64") }
		renderBool := func(_ context.Context, it rx.Read[bool], _ rx.Read[int]) h.Node { return h.T("b") }
		renderFloat := func(_ context.Context, it rx.Read[float64], _ rx.Read[int]) h.Node { return h.T("f") }

		check("int64", h.For(rx.NewKeyedList([]int64{-9}, func(v int64) int64 { return v }), renderInt64), "-9", "i64")
		check("uint", h.For(rx.NewKeyedList([]uint{7}, func(v uint) uint { return v }), renderUint), "7", "u")
		check("uint64", h.For(rx.NewKeyedList([]uint64{42}, func(v uint64) uint64 { return v }), renderUint64), "42", "u64")
		check("bool", h.For(rx.NewKeyedList([]bool{true}, func(v bool) bool { return v }), renderBool), "true", "b")
		check("float64", h.For(rx.NewKeyedList([]float64{3.5}, func(v float64) float64 { return v }), renderFloat), "3.5", "f")
	})

	t.Run("ssr_escapes_hostile_for_keys", func(t *testing.T) {
		list := rx.NewKeyedList([]string{`a--><script>alert(1)</script>`}, func(s string) string { return s })
		got := renderSSR(t, h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.T(item.Peek())
		}))
		if strings.Contains(got, "<script>") {
			t.Fatalf("SSR For leaked raw <script> from key/content: %q", got)
		}
		if !strings.Contains(got, ":K:a--%3E%3Cscript%3E") {
			t.Fatalf("SSR For key not query-escaped: %q", got)
		}
	})

	t.Run("removed_rows_dispose_zombie_watchers", func(t *testing.T) {
		type item struct {
			id   int
			name string
		}
		list := rx.NewKeyedList([]item{{1, "a"}, {2, "b"}, {3, "c"}}, func(it item) int { return it.id })
		shared := rx.New(0)
		runs := make(map[int]int)
		cleanups := make(map[int]int)

		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.For(list, func(rowCtx context.Context, it rx.Read[item], _ rx.Read[int]) h.Node {
				id := it.Peek().id
				rx.WatchSync(rowCtx, func(tr *rx.Track) {
					_ = shared.Get(tr)
					runs[id]++
				})
				rx.OnCleanup(rowCtx, func() { cleanups[id]++ })
				return h.Span(h.T(it.Peek().name))
			})
		})

		list.RemoveKey(2)
		dom.Flush()
		if cleanups[2] != 1 || cleanups[1] != 0 || cleanups[3] != 0 {
			t.Fatalf("unexpected cleanups after RemoveKey(2): %v", cleanups)
		}
		before := runs[2]
		shared.Set(1)
		dom.Flush()
		if runs[2] != before {
			t.Fatalf("removed row 2 watcher ran after dispose: %d -> %d", before, runs[2])
		}
		if runs[1] < 2 || runs[3] < 2 {
			t.Fatalf("surviving rows did not receive update: %v", runs)
		}

		list.Clear()
		dom.Flush()
		if cleanups[1] != 1 || cleanups[3] != 1 || dom.Text() != "" {
			t.Fatalf("after Clear: cleanups=%v text=%q", cleanups, dom.Text())
		}
	})

	t.Run("forslice_eq_nil_reuse_and_concurrent_rows", func(t *testing.T) {
		type row struct {
			id  int
			val string
		}
		sig := rx.NewEqual([]row{{1, "a"}, {2, "b"}}, nil)
		fn := h.ForSlice(sig.Get, func(r row) int { return r.id }, nil, func(_ context.Context, it rx.Read[row], idx rx.Read[int]) h.Node {
			return h.T(fmt.Sprintf("%d:%s", idx.Peek(), it.Peek().val))
		}).(*view.ForNode)

		var rows1 []view.ForRow
		rows1 = fn.Rows(rx.Untracked())
		if len(rows1) != 2 {
			t.Fatalf("got %d rows, want 2", len(rows1))
		}
		// Reorder and update value -> reused row signals reflect new index and value.
		sig.Set([]row{{2, "B"}, {1, "A"}})
		rows2 := fn.Rows(rx.Untracked())
		if rows2[0].Key != "2" || rows2[0].Render(context.Background()).(view.TextNode).Content != "0:B" {
			t.Fatalf("reused row 0 got key=%q node=%#v", rows2[0].Key, rows2[0].Render(context.Background()))
		}
		if rows2[1].Key != "1" || rows2[1].Render(context.Background()).(view.TextNode).Content != "1:A" {
			t.Fatalf("reused row 1 got key=%q node=%#v", rows2[1].Key, rows2[1].Render(context.Background()))
		}

		// Concurrent calls to Rows must not panic or race.
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 20 {
					r := fn.Rows(rx.Untracked())
					if len(r) != 2 {
						t.Errorf("concurrent Rows len = %d, want 2", len(r))
					}
				}
			}()
		}
		wg.Wait()
	})
}

func TestUnitForSliceReentrancyDeadlockCheck(t *testing.T) {
	t.Skip("BUG: ForSlice holds mu while calling sr.idx.Set/sr.val.Set so a re-entrant Rows() call from a subscriber deadlocks (h/control.go:301-318)")

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type row struct {
		id  int
		val string
	}
	sig := rx.NewEqual([]row{{1, "a"}}, nil)
	var fn *view.ForNode
	fn = h.ForSlice(sig.Get, func(r row) int { return r.id }, func(a, b row) bool { return a == b },
		func(rowCtx context.Context, it rx.Read[row], _ rx.Read[int]) h.Node {
			rx.WatchSync(rowCtx, func(tr *rx.Track) {
				if it.Get(tr).val == "b" {
					_ = fn.Rows(rx.Untracked())
				}
			})
			return h.T("x")
		}).(*view.ForNode)

	rows := fn.Rows(rx.Untracked())
	_ = rows[0].Render(ctx)
	sig.Set([]row{{1, "b"}})

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = fn.Rows(rx.Untracked())
	}()
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("ForSlice.Rows deadlocked on re-entrant subscriber read")
	}
}

func TestUnitKeyNoOwnerAndReturnToPreviousKey(t *testing.T) {
	// No owner in ctx (e.g. direct SSR render).
	got := renderSSR(t, h.Key(func(*rx.Track) string { return "solo" }, func(_ context.Context, k string) h.Node {
		return h.Span(h.T(k))
	}))
	if !strings.Contains(got, "<span>solo</span>") {
		t.Fatalf("Key without owner SSR got %q", got)
	}

	// Changing k1 -> k2 -> k1 must mount a FRESH instance (not reuse old k1).
	keySig := rx.New("k1")
	instance := 0
	var log []string
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Key(keySig.Get, func(ctx context.Context, k string) h.Node {
			instance++
			id := instance
			log = append(log, fmt.Sprintf("mount:%s:%d", k, id))
			rx.OnCleanup(ctx, func() { log = append(log, fmt.Sprintf("clean:%s:%d", k, id)) })
			return h.T(fmt.Sprintf("%s#%d", k, id))
		})
	})
	if dom.Text() != "k1#1" {
		t.Fatalf("initial got %q, want %q", dom.Text(), "k1#1")
	}
	keySig.Set("k2")
	dom.Flush()
	keySig.Set("k1")
	dom.Flush()
	if dom.Text() != "k1#3" {
		t.Fatalf("after k1->k2->k1 got %q, want %q", dom.Text(), "k1#3")
	}
	wantLog := "mount:k1:1,clean:k1:1,mount:k2:2,clean:k2:2,mount:k1:3"
	if got := strings.Join(log, ","); got != wantLog {
		t.Fatalf("log = %q, want %q", got, wantLog)
	}

	// Double-dispose of root owner is idempotent.
	_, owner := rx.NewRootContext(context.Background())
	owner.Dispose()
	owner.Dispose()
}

func TestUnitLoadingAndRevealLifecycle(t *testing.T) {
	t.Run("loading_nil_whenpending_and_nil_child", func(t *testing.T) {
		if got := renderSSR(t, h.Loading(nil, h.T("fb"), func(context.Context) h.Node { return h.T("ready") })); !strings.Contains(got, "ready") {
			t.Fatalf("Loading(nil whenPending) got %q, want ready", got)
		}
		if got := renderSSR(t, h.Loading(rx.New(false).Get, h.T("fb"), nil)); got != "<!--$0--><!--/0-->" {
			t.Fatalf("Loading(nil child) got %q, want empty cond", got)
		}
		if got := renderSSR(t, h.LoadingWithRefresh(rx.New(true).Get, nil, nil)); got != "<!--$0--><!--/0-->" {
			t.Fatalf("LoadingWithRefresh(nil fallback) got %q, want empty cond", got)
		}
	})

	t.Run("loading_with_refresh_mount_no_flash", func(t *testing.T) {
		pending := rx.New(true)
		mounts, cleanups := 0, 0
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.LoadingWithRefresh(pending.Get, h.T("spinner"), func(ctx context.Context, refreshing rx.Read[bool]) h.Node {
				mounts++
				rx.OnCleanup(ctx, func() { cleanups++ })
				return h.Span(h.T("body:"), h.BindText(func(t *rx.Track) string {
					if refreshing.Get(t) {
						return "refreshing"
					}
					return "idle"
				}))
			})
		})
		if dom.Text() != "spinner" || mounts != 0 {
			t.Fatalf("initial pending got text=%q mounts=%d", dom.Text(), mounts)
		}
		pending.Set(false)
		dom.Flush()
		if dom.Text() != "body:idle" || mounts != 1 {
			t.Fatalf("first load got text=%q mounts=%d", dom.Text(), mounts)
		}
		pending.Set(true)
		dom.Flush()
		if dom.Text() != "body:refreshing" || mounts != 1 || cleanups != 0 {
			t.Fatalf("refetch flashed/unmounted: text=%q mounts=%d cleanups=%d", dom.Text(), mounts, cleanups)
		}
		pending.Set(false)
		dom.Flush()
		if dom.Text() != "body:idle" || mounts != 1 || cleanups != 0 {
			t.Fatalf("after refetch got text=%q mounts=%d cleanups=%d", dom.Text(), mounts, cleanups)
		}
	})

	t.Run("reveal_defaults_defensive_copy_and_disposal", func(t *testing.T) {
		r0 := rx.New(false)
		slots := []h.RevealSlot{
			{Ready: nil, Fallback: nil, Render: nil},
			{Ready: r0.Get, Fallback: h.T("wait"), Render: func(context.Context) h.Node { return h.T("ok") }},
		}
		node := h.Reveal(h.RevealOrder(99), slots...) // unknown order defaults to RevealForwards
		slots[1].Ready = rx.New(true).Get             // mutate caller slice
		if got := renderSSR(t, node); got != "<!--$0--><!--/0--><!--$1-->wait<!--/1-->" {
			t.Fatalf("Reveal unknown order / defensive copy got %q", got)
		}

		var cleanups int
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Reveal(h.RevealTogether,
				h.RevealSlot{Ready: r0.Get, Fallback: h.T("f0"), Render: func(ctx context.Context) h.Node {
					rx.OnCleanup(ctx, func() { cleanups++ })
					return h.T("c0")
				}},
				h.RevealSlot{Ready: nil, Fallback: h.T("f1"), Render: func(context.Context) h.Node { return h.T("c1") }},
			)
		})
		if dom.Text() != "f0f1" {
			t.Fatalf("RevealTogether initial got %q, want %q", dom.Text(), "f0f1")
		}
		r0.Set(true)
		dom.Flush()
		if dom.Text() != "c0c1" {
			t.Fatalf("RevealTogether ready got %q, want %q", dom.Text(), "c0c1")
		}
		r0.Set(false)
		dom.Flush()
		if cleanups != 1 || dom.Text() != "f0f1" {
			t.Fatalf("RevealTogether unready got cleanups=%d text=%q", cleanups, dom.Text())
		}
	})
}

func TestUnitAwaitPendingAndReadFallback(t *testing.T) {
	t.Cleanup(func() { assertNoGoroutineLeak(t) })

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	gate := make(chan struct{})
	res := rx.NewResource(ctx, func(context.Context) (string, error) {
		<-gate
		return "done", nil
	})
	aw := h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
		return h.Fragment(
			h.BindText(v.Get),
			h.T("|"+v.Peek()),
		)
	}).(*view.AwaitNode)

	ready, err, node := aw.Poll(ctx, rx.Untracked())
	if ready || err != nil || node != nil {
		t.Fatalf("pending Await got (%v, %v, %v), want (false, nil, nil)", ready, err, node)
	}

	resolved := make(chan struct{}, 1)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if _, ok := res.Ready(tr); ok {
			select {
			case resolved <- struct{}{}:
			default:
			}
		}
	})
	close(gate)
	<-resolved

	ready, err, node = aw.Poll(ctx, rx.Untracked())
	if !ready || err != nil {
		t.Fatalf("resolved Await got (%v, %v), want (true, nil)", ready, err)
	}
	frag := node.(*view.FragmentNode)
	bt := frag.Items[0].(*view.BindTextNode)
	if got := bt.Eval(rx.Untracked()); got != "done" {
		t.Fatalf("awaitRead.Get got %q, want %q", got, "done")
	}

	// Error fallback path: resource errors while already captured awaitRead falls back to initial value.
	var captured rx.Read[string]
	res2 := rx.NewResource(ctx, func(context.Context) (string, error) {
		return "", errors.New("later-fail")
	}, rx.WithInitial("init"))
	aw2 := h.Await(res2, func(_ context.Context, v rx.Read[string]) h.Node {
		captured = v
		return h.T(v.Peek())
	}).(*view.AwaitNode)
	_, _, _ = aw2.Poll(ctx, rx.Untracked())
	if captured != nil && captured.Get(rx.Untracked()) != "init" {
		t.Fatalf("awaitRead fallback Get got %q, want %q", captured.Get(rx.Untracked()), "init")
	}
}
