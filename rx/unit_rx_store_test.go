package rx_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// unitGuardCompiledOutInProduction reports whether the dev-only guard that
// reports code is compiled out under -tags production. Other codes (for
// example FW-RX-NO-OWNER from MustUse) still panic in production builds.
func unitGuardCompiledOutInProduction(code errcode.Code) bool {
	switch code {
	case errcode.RXStaleTrack, errcode.RXMemoWrite, errcode.RXDupKey:
		return true
	}
	return false
}

func assertUnitErrCode(t *testing.T, fn func(), want errcode.Code) {
	t.Helper()
	if isProductionBuild && unitGuardCompiledOutInProduction(want) {
		// Production builds compile this dev guard out: the call must complete
		// without panicking (see validateTrack, checkMemoWrite, RXDupKey sites).
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panic %v in production build, want the %s guard compiled out", r, want)
			}
		}()
		fn()
		return
	}
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("got panic nil, want code %s", want)
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("got panic %T (%v), want error with code %s", r, r, want)
		}
		var ec *errcode.Error
		if !errors.As(err, &ec) || ec == nil {
			t.Fatalf("got error %T (%v), want *errcode.Error with code %s", err, err, want)
		}
		if ec.Code != want {
			t.Fatalf("got error code %q, want %q (err=%v)", ec.Code, want, err)
		}
	}()
	fn()
}

func TestUnitStoreLensAndComposeEdges(t *testing.T) {
	t.Parallel()

	t.Run("ComposeLens with nil dst and nil inner or outer lens", func(t *testing.T) {
		outer := rx.NewLens(
			func(u userRecord) profileRecord { return u.Profile },
			func(u *userRecord, p profileRecord) { u.Profile = p },
		)
		inner := rx.NewLens(
			func(p profileRecord) string { return p.Bio },
			func(p *profileRecord, b string) { p.Bio = b },
		)
		composed := rx.ComposeLens(outer, inner)

		// nil dst is a safe no-op.
		composed.Set(nil, "ignored")

		var zeroLens rx.Lens[profileRecord, string]
		withZeroInner := rx.ComposeLens(outer, zeroLens)
		u := userRecord{Name: "Grace", Profile: profileRecord{Bio: "Compiler"}}
		if got := withZeroInner.Get(u); got != "" {
			t.Fatalf("got %q, want %q", got, "")
		}
		withZeroInner.Set(&u, "mutated")
		if got := u.Profile.Bio; got != "Compiler" {
			t.Fatalf("got %q, want %q", got, "Compiler")
		}
	})

	t.Run("FieldEqual suppresses update when setter clamps to current value", func(t *testing.T) {
		type clamped struct{ Level int }
		clampLens := rx.NewLens(
			func(c clamped) int { return c.Level },
			func(c *clamped, v int) {
				if v < 0 {
					v = 0
				}
				if v > 10 {
					v = 10
				}
				c.Level = v
			},
		)
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		s := rx.NewStore(clamped{Level: 10})
		level := rx.Field(s, clampLens)

		fieldRuns, wholeRuns := 0, 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = level.Get(tr)
			fieldRuns++
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = s.Get(tr)
			wholeRuns++
		})

		level.Set(999)
		if got := level.Peek(); got != 10 {
			t.Fatalf("got %d, want 10", got)
		}
		if fieldRuns != 1 || wholeRuns != 1 {
			t.Fatalf("got runs (field=%d, whole=%d), want (1, 1)", fieldRuns, wholeRuns)
		}

		level.Set(5)
		if got := level.Peek(); got != 5 {
			t.Fatalf("got %d, want 5", got)
		}
		if fieldRuns != 2 || wholeRuns != 2 {
			t.Fatalf("got runs (field=%d, whole=%d), want (2, 2)", fieldRuns, wholeRuns)
		}
	})

	t.Run("FieldEqual with read-only lens and nil eq vs non-nil eq", func(t *testing.T) {
		readOnly := rx.NewLens(func(n noteRecord) string { return n.Title }, nil)
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		s := rx.NewStore(noteRecord{Title: "orig"})
		fEq := rx.Field(s, readOnly)
		fNoEq := rx.FieldEqual(s, readOnly, nil)

		eqRuns, noEqRuns := 0, 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = fEq.Get(tr)
			eqRuns++
		})
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = fNoEq.Get(tr)
			noEqRuns++
		})

		fEq.Set("different")
		if got := fEq.Peek(); got != "orig" {
			t.Fatalf("got %q, want %q", got, "orig")
		}
		if eqRuns != 1 || noEqRuns != 1 {
			t.Fatalf("got runs (eq=%d, noEq=%d), want (1, 1)", eqRuns, noEqRuns)
		}
	})

	t.Run("FieldEqual with write-only lens updates backing store", func(t *testing.T) {
		writeOnly := rx.NewLens[noteRecord, string](nil, func(n *noteRecord, v string) {
			n.Title = v
		})
		s := rx.NewStore(noteRecord{Title: "init"})
		f := rx.Field(s, writeOnly)
		if got := f.Peek(); got != "" {
			t.Fatalf("got %q, want %q", got, "")
		}
		f.Set("written")
		if got := s.Peek().Title; got != "written" {
			t.Fatalf("got %q, want %q", got, "written")
		}
		if got := f.Peek(); got != "written" {
			t.Fatalf("got %q, want %q", got, "written")
		}
	})

	t.Run("FieldEqual with custom case-insensitive equality", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		s := rx.NewStore(noteRecord{Title: "Hello"})
		title := rx.FieldEqual(s, noteTitleLens, strings.EqualFold)
		runs := 0
		rx.WatchSync(ctx, func(tr *rx.Track) {
			_ = title.Get(tr)
			runs++
		})
		title.Set("HELLO")
		if runs != 1 {
			t.Fatalf("got runs=%d, want 1", runs)
		}
		title.Set("World")
		if runs != 2 {
			t.Fatalf("got runs=%d, want 2", runs)
		}
	})
}

func TestUnitStoreErrorCodes(t *testing.T) {
	t.Parallel()

	var nilStore *rx.Store[noteRecord]
	var nilField *rx.FieldSignal[string]
	var nilKF *rx.KeyedFieldSignal[string]
	emptyKF := rx.KeyedField[int, noteRecord, string](context.Background(), nil, nil, noteTitleLens)
	s := rx.NewStore(noteRecord{ID: 1, Title: "a"})
	f := rx.Field(s, noteTitleLens)
	list := rx.NewKeyedListEqual([]noteRecord{{ID: 1, Title: "a"}}, func(n noteRecord) int { return n.ID }, nil)
	sel := rx.New(1)

	t.Run("nil track panics RXStaleTrack", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		kf := rx.KeyedField(ctx, list, sel.Get, noteTitleLens)

		cases := []struct {
			name string
			fn   func()
		}{
			{"nilStore.Get(nil)", func() { _ = nilStore.Get(nil) }},
			{"store.Get(nil)", func() { _ = s.Get(nil) }},
			{"nilField.Get(nil)", func() { _ = nilField.Get(nil) }},
			{"field.Get(nil)", func() { _ = f.Get(nil) }},
			{"nilKF.Get(nil)", func() { _ = nilKF.Get(nil) }},
			{"emptyKF.Get(nil)", func() { _ = emptyKF.Get(nil) }},
			{"keyedField.Get(nil)", func() { _ = kf.Get(nil) }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				assertUnitErrCode(t, tc.fn, errcode.RXStaleTrack)
			})
		}
	})

	t.Run("writes inside Memo panic RXMemoWrite", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)
		kf := rx.KeyedField(ctx, list, sel.Get, noteTitleLens)

		cases := []struct {
			name string
			fn   func()
		}{
			{"store.Set", func() { s.Set(noteRecord{ID: 2}) }},
			{"store.Update", func() { s.Update(func(n *noteRecord) { n.Title = "b" }) }},
			{"field.Set", func() { f.Set("b") }},
			{"field.Update", func() { f.Update(func(v string) string { return v + "!" }) }},
			{"keyedField.Set", func() { kf.Set("b") }},
			{"keyedField.Update", func() { kf.Update(func(v string) string { return v + "!" }) }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				m := rx.NewMemo(ctx, func(_ *rx.Track) int {
					tc.fn()
					return 1
				})
				assertUnitErrCode(t, func() {
					_ = m.Get(rx.Untracked())
				}, errcode.RXMemoWrite)
			})
		}
	})
}

func TestUnitStoreUpdateNoOpAndPanicSafety(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	type pair struct{ A, B int }
	s := rx.NewStoreEqual(pair{A: 1, B: 2}, func(x, y pair) bool { return x == y })
	a := rx.Field(s, rx.NewLens(func(p pair) int { return p.A }, func(p *pair, v int) { p.A = v }))

	wholeRuns, aRuns := 0, 0
	rx.WatchSync(ctx, func(tr *rx.Track) { _ = s.Get(tr); wholeRuns++ })
	rx.WatchSync(ctx, func(tr *rx.Track) { _ = a.Get(tr); aRuns++ })

	s.Update(nil)
	s.Update(func(p *pair) {}) // equal no-op
	a.Update(nil)
	a.Update(func(v int) int { return v }) // equal no-op

	if wholeRuns != 1 || aRuns != 1 {
		t.Fatalf("got runs (whole=%d, a=%d), want (1, 1)", wholeRuns, aRuns)
	}

	// Panicking Update callback leaves store unlocked and usable.
	func() {
		defer func() { _ = recover() }()
		s.Update(func(p *pair) { panic("boom update") })
	}()
	s.Set(pair{A: 3, B: 4})
	if got := s.Peek(); got != (pair{A: 3, B: 4}) {
		t.Fatalf("got %+v, want {A:3 B:4}", got)
	}

	// Panicking Store equality predicate leaves store unlocked and usable.
	boomEq := false
	s2 := rx.NewStoreEqual(0, func(x, y int) bool {
		if boomEq {
			panic("boom eq")
		}
		return x == y
	})
	boomEq = true
	func() {
		defer func() { _ = recover() }()
		s2.Set(1)
	}()
	boomEq = false
	s2.Set(2)
	if got := s2.Peek(); got != 2 {
		t.Fatalf("got %d, want 2", got)
	}

	t.Run("zero-value lens Set does not diverge field signal from store", func(t *testing.T) {
		var zeroLens rx.Lens[pair, int]
		fZero := rx.Field(s, zeroLens)
		fZero.Set(99)
		if got := fZero.Peek(); got != 0 {
			t.Fatalf("got %d, want 0", got)
		}
	})
}

func TestUnitStoreFieldScopedEdges(t *testing.T) {
	t.Parallel()

	t.Run("nil store and nil ctx", func(t *testing.T) {
		var nilStore *rx.Store[noteRecord]
		f := rx.FieldScoped(nil, nilStore, noteTitleLens)
		f.Set("ok")
		if got := f.Peek(); got != "ok" {
			t.Fatalf("got %q, want %q", got, "ok")
		}
		f.Dispose()

		s := rx.NewStore(noteRecord{Title: "hello"})
		f2 := rx.FieldScoped(nil, s, noteTitleLens)
		if got := f2.Peek(); got != "hello" {
			t.Fatalf("got %q, want %q", got, "hello")
		}
		f2.Dispose()
		f2.Dispose()
	})

	t.Run("already-disposed owner snapshots without attaching hook", func(t *testing.T) {
		var gets atomic.Int32
		lens := rx.NewLens(
			func(n noteRecord) string { gets.Add(1); return n.Title },
			func(n *noteRecord, v string) { n.Title = v },
		)
		s := rx.NewStore(noteRecord{Title: "snap"})
		ctx, owner := rx.NewRootContext(context.Background())
		owner.Dispose()

		f := rx.FieldScoped(ctx, s, lens)
		if got := f.Peek(); got != "snap" {
			t.Fatalf("got %q, want %q", got, "snap")
		}
		before := gets.Load()
		s.Set(noteRecord{Title: "after"})
		if got := gets.Load(); got != before {
			t.Fatalf("got lens gets=%d, want %d", got, before)
		}
		f.Set("ignored")
		f.Update(func(v string) string { return "ignored" })
		f.Dispose()
		if got := s.Peek().Title; got != "after" {
			t.Fatalf("got %q, want %q", got, "after")
		}
	})

	t.Run("owner dispose stops context AfterFunc registration", func(t *testing.T) {
		baseCtx, cancel := context.WithCancel(context.Background())
		ctx, owner := rx.NewRootContext(baseCtx)
		s := rx.NewStore(noteRecord{Title: "v1"})
		f := rx.FieldScoped(ctx, s, noteTitleLens)

		owner.Dispose()
		cancel()
		f.Dispose()
		s.Set(noteRecord{Title: "v2"})
		if got := f.Peek(); got != "v1" {
			t.Fatalf("got %q, want %q", got, "v1")
		}
	})

	t.Run("Field.Update disposed during fn does not mutate store", func(t *testing.T) {
		s := rx.NewStore(noteRecord{Title: "init"})
		f := rx.Field(s, noteTitleLens)
		f.Update(func(cur string) string {
			f.Dispose()
			return "stale"
		})
		if got := s.Peek().Title; got != "init" {
			t.Fatalf("got %q, want %q", got, "init")
		}
		if got := f.Peek(); got != "init" {
			t.Fatalf("got %q, want %q", got, "init")
		}
	})
}

func TestUnitStoreKeyedFieldEdges(t *testing.T) {
	t.Parallel()

	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	list := rx.NewKeyedListEqual([]noteRecord{
		{ID: 1, Title: "One", Body: "B1"},
		{ID: 2, Title: "Two", Body: "B2"},
	}, func(n noteRecord) int { return n.ID }, nil)

	sel := rx.New(1)
	kf := rx.KeyedFieldEqual(ctx, list, sel.Get, noteTitleLens, strings.EqualFold)

	runs := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = kf.Get(tr)
		runs++
	})

	// Case-only edit suppressed by EqualFold.
	list.UpdateKey(1, func(n *noteRecord) { n.Title = "ONE" })
	if runs != 1 {
		t.Fatalf("got runs=%d, want 1", runs)
	}

	// Reordering the list leaves selected row title equal -> memo suppresses notification.
	list.SetAll([]noteRecord{
		{ID: 2, Title: "Two", Body: "B2"},
		{ID: 1, Title: "ONE", Body: "B1"},
	})
	if runs != 1 {
		t.Fatalf("got runs=%d after reorder, want 1", runs)
	}

	// Update(nil) is a no-op.
	kf.Update(nil)
	if runs != 1 {
		t.Fatalf("got runs=%d after nil Update, want 1", runs)
	}

	// Missing key Update does not invoke fn.
	sel.Set(math.MaxInt)
	called := false
	kf.Update(func(v string) string {
		called = true
		return "nope"
	})
	if called {
		t.Fatal("got fn called=true for missing key, want false")
	}

	// Nil ctx falls back to unmemoized reads.
	kfNilCtx := rx.KeyedField(nil, list, func(*rx.Track) int { return 2 }, noteTitleLens)
	if got := kfNilCtx.Peek(); got != "Two" {
		t.Fatalf("got %q, want %q", got, "Two")
	}
}

func TestUnitStoreDevtoolsEdges(t *testing.T) {
	t.Cleanup(devhook.ResetStoreTimelines)
	devhook.ResetStoreTimelines()

	var nilStore *rx.Store[int]
	if got := nilStore.SetDebugName(context.Background(), "nil"); got != nil {
		t.Fatalf("got %v, want nil", got)
	}

	s := rx.NewStore(1)
	// Empty name returns s unchanged and registers nothing.
	if got := s.SetDebugName(context.Background(), ""); got != s {
		t.Fatalf("got %p, want %p", got, s)
	}
	// Nil ctx, already-disposed owner, and already-cancelled ctx must not panic.
	dCtx, dOwner := rx.NewRootContext(context.Background())
	dOwner.Dispose()
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()

	if got := s.SetDebugName(dCtx, "disposed"); got != s {
		t.Fatalf("got %p, want %p", got, s)
	}
	if got := s.SetDebugName(cCtx, "cancelled"); got != s {
		t.Fatalf("got %p, want %p", got, s)
	}
	if got := s.SetDebugName(nil, "no-ctx"); got != s {
		t.Fatalf("got %p, want %p", got, s)
	}
	if devhook.Enabled {
		tls := devhook.StoreTimelines()
		if len(tls) != 1 || tls[0].Name != "no-ctx" {
			t.Fatalf("got timelines %+v, want single store \"no-ctx\"", tls)
		}
		// Unregistering manually via ResetStoreTimelines clears it.
		devhook.ResetStoreTimelines()
		if got := devhook.StoreTimelines(); len(got) != 0 {
			t.Fatalf("got %+v, want empty", got)
		}
	}
}

func TestUnitDIEdges(t *testing.T) {
	t.Parallel()

	kStr1 := rx.NewKey[string]()
	kStr2 := rx.NewKey[string]()
	kPtr := rx.NewKey[*noteRecord]()
	kInt := rx.NewKey[int]()

	t.Run("nil context Provide Use MustUse", func(t *testing.T) {
		if v, ok := rx.Use(nil, kStr1); ok || v != "" {
			t.Fatalf("got (%q, %v), want (\"\", false)", v, ok)
		}
		assertUnitErrCode(t, func() {
			_ = rx.MustUse(nil, kStr1)
		}, errcode.RXNoOwner)

		ctx := rx.Provide(nil, kStr1, "from-nil")
		if got := rx.MustUse(ctx, kStr1); got != "from-nil" {
			t.Fatalf("got %q, want %q", got, "from-nil")
		}
	})

	t.Run("same-type keys do not collide and child shadows parent", func(t *testing.T) {
		parent := rx.Provide(context.Background(), kStr1, "parent-1")
		child := rx.Provide(parent, kStr1, "child-1")
		child = rx.Provide(child, kStr2, "child-2")

		if got := rx.MustUse(parent, kStr1); got != "parent-1" {
			t.Fatalf("parent kStr1 got %q, want %q", got, "parent-1")
		}
		if _, ok := rx.Use(parent, kStr2); ok {
			t.Fatal("parent kStr2 got ok=true, want false")
		}
		if got := rx.MustUse(child, kStr1); got != "child-1" {
			t.Fatalf("child kStr1 got %q, want %q", got, "child-1")
		}
		if got := rx.MustUse(child, kStr2); got != "child-2" {
			t.Fatalf("child kStr2 got %q, want %q", got, "child-2")
		}
	})

	t.Run("zero value and typed nil pointer are present", func(t *testing.T) {
		ctx := rx.Provide(context.Background(), kInt, 0)
		ctx = rx.Provide(ctx, kPtr, nil)

		if v, ok := rx.Use(ctx, kInt); !ok || v != 0 {
			t.Fatalf("got (%d, %v), want (0, true)", v, ok)
		}
		if v := rx.MustUse(ctx, kInt); v != 0 {
			t.Fatalf("got %d, want 0", v)
		}
		if v, ok := rx.Use(ctx, kPtr); !ok || v != nil {
			t.Fatalf("got (%v, %v), want (nil, true)", v, ok)
		}
		if v := rx.MustUse(ctx, kPtr); v != nil {
			t.Fatalf("got %v, want nil", v)
		}
	})

	t.Run("concurrent NewKey produces unique keys", func(t *testing.T) {
		const n = 32
		keys := make([]rx.Key[int], n)
		var wg sync.WaitGroup
		wg.Add(n)
		for i := range n {
			go func() {
				defer wg.Done()
				keys[i] = rx.NewKey[int]()
			}()
		}
		wg.Wait()

		ctx := context.Background()
		for i, k := range keys {
			ctx = rx.Provide(ctx, k, i+1)
		}
		for i, k := range keys {
			if got := rx.MustUse(ctx, k); got != i+1 {
				t.Fatalf("key[%d] got %d, want %d", i, got, i+1)
			}
		}
	})
}
