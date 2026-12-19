package h_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type testElHandle struct {
	connected atomic.Bool
}

func (e *testElHandle) Focus()                         {}
func (e *testElHandle) Blur()                          {}
func (e *testElHandle) ScrollIntoView(view.ScrollOpts) {}
func (e *testElHandle) ShowModal()                     {}
func (e *testElHandle) Close()                         {}
func (e *testElHandle) Select()                        {}
func (e *testElHandle) BoundingRect() view.Rect        { return view.Rect{Width: 120, Height: 40} }
func (e *testElHandle) IsConnected() bool              { return e.connected.Load() }
func (e *testElHandle) RawJS() (any, bool)             { return nil, false }

func flattenItems(it h.Item, out *[]h.Item) {
	if it == nil {
		return
	}
	if g, ok := it.(view.ItemGroup); ok {
		for _, sub := range g.Items {
			flattenItems(sub, out)
		}
		return
	}
	*out = append(*out, it)
}

func extractItems(it h.Item) []h.Item {
	var out []h.Item
	flattenItems(it, &out)
	return out
}

func TestAttachLifecycleAndCleanupOrdering(t *testing.T) {
	if h.Attach(nil) != nil {
		t.Fatal("Attach(nil) must return nil")
	}
	if h.AttachContext(nil) != nil {
		t.Fatal("AttachContext(nil) must return nil")
	}

	ctx, owner := rx.NewRootContext(context.Background())
	count := rx.New(1)
	var log []string
	var cleanupCalls int
	var connectedOnLastCleanup bool

	hook := h.Attach(func(tr *rx.Track, el *h.ElRef) func() {
		v := count.Get(tr)
		if !el.IsConnected() {
			t.Fatalf("expected connected ElRef during attach run %d", v)
		}
		if v == 1 {
			log = append(log, "run:1")
		} else {
			log = append(log, "run:2")
		}
		cur := v
		return func() {
			cleanupCalls++
			connectedOnLastCleanup = el.IsConnected()
			if cur == 1 {
				log = append(log, "cleanup:1")
			} else {
				log = append(log, "cleanup:2")
			}
		}
	})

	mh, ok := hook.(view.MountHook)
	if !ok {
		t.Fatalf("Attach returned %T, want view.MountHook", hook)
	}

	handle := &testElHandle{}
	handle.connected.Store(true)
	mh.Fn(ctx, handle)

	if len(log) != 1 || log[0] != "run:1" {
		t.Fatalf("after mount log=%v, want [run:1]", log)
	}

	// Updating tracked signal must run previous cleanup FIRST, then re-run fn.
	count.Set(2)
	want := []string{"run:1", "cleanup:1", "run:2"}
	if len(log) != len(want) {
		t.Fatalf("after update log=%v, want %v", log, want)
	}
	for i := range want {
		if log[i] != want[i] {
			t.Fatalf("log[%d]=%q, want %q (full=%v)", i, log[i], want[i], log)
		}
	}

	// Dispose must run final cleanup exactly once while el is still bound.
	owner.Dispose()
	owner.Dispose() // idempotent
	if cleanupCalls != 2 {
		t.Fatalf("cleanupCalls=%d, want 2", cleanupCalls)
	}
	if !connectedOnLastCleanup {
		t.Fatal("expected ElRef to remain bound during final attach cleanup")
	}
	if log[3] != "cleanup:2" {
		t.Fatalf("final log entry=%q, want cleanup:2", log[3])
	}
}

func TestAttachContextAndNoOwner(t *testing.T) {
	// With owner context.
	type key struct{}
	base := context.WithValue(context.Background(), key{}, "ok")
	ctx, owner := rx.NewRootContext(base)
	defer owner.Dispose()

	var gotVal any
	mh := h.AttachContext(func(c context.Context, _ *rx.Track, _ *h.ElRef) func() {
		gotVal = c.Value(key{})
		return nil
	}).(view.MountHook)

	handle := &testElHandle{}
	handle.connected.Store(true)
	mh.Fn(ctx, handle)
	if gotVal != "ok" {
		t.Fatalf("AttachContext ctx value=%v, want ok", gotVal)
	}

	// Without owner: runs once untracked without panicking.
	runs := 0
	mhNoOwner := h.Attach(func(_ *rx.Track, el *h.ElRef) func() {
		runs++
		if !el.IsConnected() {
			t.Fatal("expected connected ElRef without owner")
		}
		return nil
	}).(view.MountHook)
	mhNoOwner.Fn(context.Background(), handle)
	if runs != 1 {
		t.Fatalf("no-owner attach runs=%d, want 1", runs)
	}
}

func TestBindValueModifiers(t *testing.T) {
	if h.BindValueWith(nil) != nil {
		t.Fatal("BindValueWith(nil) must return nil")
	}
	if h.BindValueFnWith(nil, nil) != nil {
		t.Fatal("BindValueFnWith(nil, nil) must return nil")
	}
	if h.BindNumber(nil) != nil {
		t.Fatal("BindNumber(nil) must return nil")
	}

	// Zero-modifier delegation.
	sig := rx.New("init")
	bv := h.BindValueWith(sig).(view.BindValueItem)
	if bv.Peek() != "init" {
		t.Fatalf("BindValueWith Peek=%q, want init", bv.Peek())
	}
	bv.Write("  raw  ")
	if sig.Peek() != "  raw  " {
		t.Fatalf("BindValueWith without Trim mutated value to %q", sig.Peek())
	}

	// Read-only BindValueFnWith.
	ro := h.BindValueFnWith(sig.Get, nil, h.Trim()).(view.BindValueItem)
	if ro.Write != nil || ro.Read(rx.Untracked()) != "  raw  " {
		t.Fatal("BindValueFnWith with nil setter should be read-only")
	}

	// Trim + Lowercase.
	sig2 := rx.New("")
	bvTrim := h.BindValueWith(sig2, h.Trim(), h.Lowercase()).(view.BindValueItem)
	bvTrim.Write("  HeLLo WoRLd \t ")
	if sig2.Peek() != "hello world" {
		t.Fatalf("Trim+Lowercase got %q, want %q", sig2.Peek(), "hello world")
	}

	// Trim + Uppercase.
	bvUpper := h.BindValueWith(sig2, h.Trim(), h.Uppercase()).(view.BindValueItem)
	bvUpper.Write("  go  ")
	if sig2.Peek() != "GO" {
		t.Fatalf("Trim+Uppercase got %q, want %q", sig2.Peek(), "GO")
	}

	// Lazy: BindValueItem.Write is nil; writes happen on change event.
	sigLazy := rx.New("start")
	lazyItems := extractItems(h.BindValueWith(sigLazy, h.Lazy(), h.Trim()))
	var lazyBV *view.BindValueItem
	var lazyChange *view.EventHandler
	for _, it := range lazyItems {
		switch v := it.(type) {
		case view.BindValueItem:
			cp := v
			lazyBV = &cp
		case view.EventHandler:
			if v.Event == "change" {
				cp := v
				lazyChange = &cp
			}
		}
	}
	if lazyBV == nil || lazyChange == nil {
		t.Fatalf("Lazy() missing BindValueItem or change handler: items=%v", lazyItems)
	}
	if lazyBV.Write != nil {
		t.Fatal("Lazy() must not attach input Write callback")
	}
	if lazyBV.Read(rx.Untracked()) != "start" {
		t.Fatalf("Lazy() Read=%q, want start", lazyBV.Read(rx.Untracked()))
	}
	lazyChange.Fn(view.EventData{Type: "change", Value: "  committed  "})
	if sigLazy.Peek() != "committed" {
		t.Fatalf("Lazy()+Trim() change got %q, want committed", sigLazy.Peek())
	}
}

func TestBindValueDebounceAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		sig := rx.New("")

		items := extractItems(h.BindValueWith(sig, h.Trim(), h.DebounceBind(30*time.Millisecond)))
		var bv *view.BindValueItem
		var mh *view.MountHook
		for _, it := range items {
			switch v := it.(type) {
			case view.BindValueItem:
				cp := v
				bv = &cp
			case view.MountHook:
				cp := v
				mh = &cp
			}
		}
		if bv == nil || mh == nil {
			t.Fatal("DebounceBind missing BindValueItem or MountHook")
		}

		mh.Fn(ctx, &testElHandle{})
		bv.Write("  first ")
		bv.Write("  second  ")
		if sig.Peek() != "" {
			t.Fatalf("debounced write fired immediately: %q", sig.Peek())
		}

		time.Sleep(80 * time.Millisecond)
		if sig.Peek() != "second" {
			t.Fatalf("debounced write got %q, want second", sig.Peek())
		}

		// Dispose before timer fires must cancel pending write.
		bv.Write("  cancelled  ")
		owner.Dispose()
		time.Sleep(80 * time.Millisecond)
		if sig.Peek() != "second" {
			t.Fatalf("disposed debounced write leaked: %q", sig.Peek())
		}
	})
}

func TestBindNumberWithModifiers(t *testing.T) {
	// Zero-modifier path delegates to BindFloatValue.
	num := rx.New(1.5)
	bn := h.BindNumber(num).(view.BindValueItem)
	if bn.Read(rx.Untracked()) != "1.5" {
		t.Fatalf("BindNumber Read=%q, want 1.5", bn.Read(rx.Untracked()))
	}
	bn.Write("-")
	bn.Write("1.")
	bn.Write("not-a-number")
	if num.Peek() != 1.5 {
		t.Fatalf("incomplete/invalid input clobbered signal: %v", num.Peek())
	}
	bn.Write("  -42.25  ")
	if num.Peek() != -42.25 {
		t.Fatalf("BindNumber valid write got %v, want -42.25", num.Peek())
	}

	// With Lazy().
	numLazy := rx.New(10.0)
	items := extractItems(h.BindNumber(numLazy, h.Lazy()))
	var lazyBV *view.BindValueItem
	var lazyChange *view.EventHandler
	for _, it := range items {
		switch v := it.(type) {
		case view.BindValueItem:
			cp := v
			lazyBV = &cp
		case view.EventHandler:
			if v.Event == "change" {
				cp := v
				lazyChange = &cp
			}
		}
	}
	if lazyBV == nil || lazyChange == nil || lazyBV.Write != nil {
		t.Fatal("BindNumber(Lazy()) should use read-only BindValueItem + change handler")
	}
	lazyChange.Fn(view.EventData{Type: "change", Value: "1."})
	if numLazy.Peek() != 10.0 {
		t.Fatalf("BindNumber(Lazy()) mid-typing clobbered signal: %v", numLazy.Peek())
	}
	lazyChange.Fn(view.EventData{Type: "change", Value: " 99.5 "})
	if numLazy.Peek() != 99.5 {
		t.Fatalf("BindNumber(Lazy()) got %v, want 99.5", numLazy.Peek())
	}
	numLazy.Set(7.25)
	if got := lazyBV.Read(rx.Untracked()); got != "7.25" {
		t.Fatalf("BindNumber programmatic sync got %q, want 7.25", got)
	}
}

func TestLoadingAndLoadingWithRefresh(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	pending := rx.New(true)
	var refreshSig rx.Read[bool]
	childRenders := 0

	node := h.LoadingWithRefresh(
		pending.Get,
		h.T("loading..."),
		func(_ context.Context, refreshing rx.Read[bool]) h.Node {
			childRenders++
			refreshSig = refreshing
			return h.T("content")
		},
	)
	cond := node.(*view.CondNode)

	// Initially pending -> fallback.
	if cond.When(rx.Untracked()) {
		t.Fatal("initial pending=true should show fallback (When=false)")
	}
	if fb := cond.Otherwise(ctx).(view.TextNode); fb.Content != "loading..." {
		t.Fatalf("unexpected fallback: %+v", fb)
	}

	// First load completes -> child mounts.
	pending.Set(false)
	if !cond.When(rx.Untracked()) {
		t.Fatal("after first load pending=false, When should be true")
	}
	_ = cond.Then(ctx)
	if childRenders != 1 {
		t.Fatalf("childRenders=%d, want 1", childRenders)
	}
	if refreshSig.Peek() {
		t.Fatal("refreshing should be false right after initial load")
	}

	// Subsequent refetch toggles pending=true -> MUST stay true (no unmount / fallback flash).
	pending.Set(true)
	if !cond.When(rx.Untracked()) {
		t.Fatal("refetch must not unmount child or flash fallback")
	}
	if !refreshSig.Peek() {
		t.Fatal("refreshing should be true during refetch")
	}

	// Refetch completes -> still mounted, refreshing=false.
	pending.Set(false)
	if !cond.When(rx.Untracked()) {
		t.Fatal("after refetch child must remain mounted")
	}
	if refreshSig.Peek() {
		t.Fatal("refreshing should return to false after refetch")
	}
	if childRenders != 1 {
		t.Fatalf("child should only have mounted once, got %d", childRenders)
	}

	// Loading wrapper when initially not pending mounts immediately.
	immediate := h.Loading(rx.New(false).Get, nil, func(_ context.Context) h.Node {
		return h.T("ready")
	}).(*view.CondNode)
	if !immediate.When(rx.Untracked()) {
		t.Fatal("Loading with initial pending=false should show child immediately")
	}
}

func TestRevealOrders(t *testing.T) {
	if _, ok := h.Reveal(h.RevealForwards).(view.NoneNode); !ok {
		t.Fatal("Reveal with no slots must return h.None()")
	}

	check := func(t *testing.T, order h.RevealOrder, r []*rx.Signal[bool], want [3]bool) {
		t.Helper()
		frag := h.Reveal(order,
			h.RevealSlot{Ready: r[0].Get, Fallback: h.T("f0"), Render: func(context.Context) h.Node { return h.T("c0") }},
			h.RevealSlot{Ready: r[1].Get, Fallback: h.T("f1"), Render: func(context.Context) h.Node { return h.T("c1") }},
			h.RevealSlot{Ready: r[2].Get, Fallback: h.T("f2"), Render: func(context.Context) h.Node { return h.T("c2") }},
		).(*view.FragmentNode)

		for i := 0; i < 3; i++ {
			got := frag.Items[i].(*view.CondNode).When(rx.Untracked())
			if got != want[i] {
				t.Fatalf("order=%d slot=%d got=%v want=%v", order, i, got, want[i])
			}
		}
	}

	// RevealForwards: slot i reveals only when 0..i are all ready.
	rFwd := []*rx.Signal[bool]{rx.New(false), rx.New(true), rx.New(true)}
	check(t, h.RevealForwards, rFwd, [3]bool{false, false, false})
	rFwd[0].Set(true)
	check(t, h.RevealForwards, rFwd, [3]bool{true, true, true})
	rFwd[1].Set(false)
	check(t, h.RevealForwards, rFwd, [3]bool{true, false, false})

	// RevealBackwards: slot i reveals only when i..N-1 are all ready.
	rBack := []*rx.Signal[bool]{rx.New(true), rx.New(false), rx.New(true)}
	check(t, h.RevealBackwards, rBack, [3]bool{false, false, true})
	rBack[1].Set(true)
	check(t, h.RevealBackwards, rBack, [3]bool{true, true, true})

	// RevealTogether: all wait until every slot is ready.
	rTog := []*rx.Signal[bool]{rx.New(true), rx.New(true), rx.New(false)}
	check(t, h.RevealTogether, rTog, [3]bool{false, false, false})
	rTog[2].Set(true)
	check(t, h.RevealTogether, rTog, [3]bool{true, true, true})
}
