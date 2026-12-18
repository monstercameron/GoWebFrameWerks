package a11y

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestUseIDDeterministicAndIsolated(t *testing.T) {
	t.Run("per-runtime sequence and hydration parity", func(t *testing.T) {
		ssrCtx, ssrRoot := rx.NewRootContext(context.Background())
		defer ssrRoot.Dispose()
		csrCtx, csrRoot := rx.NewRootContext(context.Background())
		defer csrRoot.Dispose()

		gotSSR := []string{
			UseID(ssrCtx, "email"),
			UseID(ssrCtx, "email"),
			UseID(ssrCtx, "password"),
		}
		gotCSR := []string{
			UseID(csrCtx, "email"),
			UseID(csrCtx, "email"),
			UseID(csrCtx, "password"),
		}
		want := []string{"email-1", "email-2", "password-3"}

		for i := range want {
			if gotSSR[i] != want[i] {
				t.Fatalf("SSR[%d]: got %q, want %q", i, gotSSR[i], want[i])
			}
			if gotCSR[i] != want[i] {
				t.Fatalf("CSR[%d]: got %q, want %q", i, gotCSR[i], want[i])
			}
		}
	})

	t.Run("child owner shares runtime counter", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		if got, want := UseID(ctx, "item"), "item-1"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		child := root.NewChild()
		childCtx := rx.WithOwner(ctx, child)
		if got, want := UseID(childCtx, "item"), "item-2"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		child.Dispose()
		if got, want := UseID(ctx, "item"), "item-3"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("empty prefix and nil context", func(t *testing.T) {
		if got, want := UseID(nil, ""), "fw-1"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if got, want := UseID(context.Background(), "btn"), "btn-1"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("WithContext without rx.Runtime", func(t *testing.T) {
		ctx := WithContext(context.Background())
		// Calling WithContext again preserves existing scope.
		ctx = WithContext(ctx)
		if got, want := UseID(ctx, "fld"), "fld-1"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if got, want := UseID(ctx, "fld"), "fld-2"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("root disposal cleans up runtime registry", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		rt, ok := rx.RuntimeFromContext(ctx)
		if !ok || rt == nil {
			t.Fatal("expected runtime in root context")
		}
		_ = UseID(ctx, "x")

		rtRegistry.mu.Lock()
		_, existsBefore := rtRegistry.m[rt]
		rtRegistry.mu.Unlock()
		if !existsBefore {
			t.Fatal("expected runtime entry in rtRegistry before dispose")
		}

		root.Dispose()

		rtRegistry.mu.Lock()
		_, existsAfter := rtRegistry.m[rt]
		rtRegistry.mu.Unlock()
		if existsAfter {
			t.Fatal("expected runtime entry to be removed after root.Dispose()")
		}
	})

	t.Run("concurrent isolation across runtimes", func(t *testing.T) {
		const workers = 8
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				ctx, root := rx.NewRootContext(context.Background())
				defer root.Dispose()
				for i := 1; i <= 10; i++ {
					got := UseID(ctx, "c")
					if got == "" {
						t.Error("got empty ID")
					}
				}
			}()
		}
		wg.Wait()
	})
}

func TestAnnounceAndAnnouncements(t *testing.T) {
	t.Run("records polite, assertive, and repeated messages", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		if got := Announcements(ctx); got != nil {
			t.Fatalf("got %v, want nil", got)
		}

		Announce(ctx, "", Polite) // ignored
		Announce(ctx, "Saved", Polite)
		Announce(ctx, "Saved", Polite)
		Announce(ctx, "Error occurred", Assertive)

		got := Announcements(ctx)
		want := []Announcement{
			{Message: "Saved", Politeness: Polite},
			{Message: "Saved", Politeness: Polite},
			{Message: "Error occurred", Politeness: Assertive},
		}
		if len(got) != len(want) {
			t.Fatalf("len: got %d, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("[%d]: got %+v, want %+v", i, got[i], want[i])
			}
		}

		// Returned slice is a defensive copy.
		got[0].Message = "mutated"
		again := Announcements(ctx)
		if again[0].Message != "Saved" {
			t.Fatalf("internal slice mutated: got %q, want %q", again[0].Message, "Saved")
		}
	})

	t.Run("bare context returns nil", func(t *testing.T) {
		Announce(context.Background(), "hello", Polite)
		if got := Announcements(context.Background()); got != nil {
			t.Fatalf("got %v, want nil", got)
		}
	})
}

func TestFocusTrapLifecycle(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("native focus trap mock requires !wasm")
	}
	t.Run("explicit release and RestoreFocus", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		escaped := false
		ref := &h.ElRef{}
		release := FocusTrap(ctx, ref, FocusTrapOpts{
			RestoreFocus:    true,
			InertBackground: true,
			OnEscape: func() {
				escaped = true
			},
		})

		s := getState(ctx)
		s.mu.Lock()
		if len(s.activeTraps) != 1 {
			s.mu.Unlock()
			t.Fatalf("activeTraps len: got %d, want 1", len(s.activeTraps))
		}
		var rec *trapRecord
		for _, r := range s.activeTraps {
			rec = r
		}
		s.mu.Unlock()

		if rec.opts.OnEscape != nil {
			rec.opts.OnEscape()
		}
		if !escaped {
			t.Fatal("expected OnEscape to be invoked")
		}

		release()
		release() // idempotent

		s.mu.Lock()
		activeCount := len(s.activeTraps)
		released := rec.released
		restored := rec.restored
		s.mu.Unlock()

		if activeCount != 0 {
			t.Fatalf("activeTraps len after release: got %d, want 0", activeCount)
		}
		if !released || !restored {
			t.Fatalf("got released=%v restored=%v, want true/true", released, restored)
		}
	})

	t.Run("owner disposal releases trap automatically", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()

		child := root.NewChild()
		childCtx := rx.WithOwner(ctx, child)

		ref := &h.ElRef{}
		_ = FocusTrap(childCtx, ref, FocusTrapOpts{RestoreFocus: false})

		s := getState(ctx)
		s.mu.Lock()
		var rec *trapRecord
		for _, r := range s.activeTraps {
			rec = r
		}
		s.mu.Unlock()
		if rec == nil {
			t.Fatal("expected active trap record")
		}

		child.Dispose()

		s.mu.Lock()
		activeCount := len(s.activeTraps)
		released := rec.released
		restored := rec.restored
		s.mu.Unlock()

		if activeCount != 0 {
			t.Fatalf("activeTraps len after owner dispose: got %d, want 0", activeCount)
		}
		if !released || restored {
			t.Fatalf("got released=%v restored=%v, want true/false", released, restored)
		}
	})

	t.Run("nil context safe no-op", func(t *testing.T) {
		release := FocusTrap(nil, nil, FocusTrapOpts{RestoreFocus: true})
		release()
	})
}

func TestTrapStackTopAndOutOfOrderRemoval(t *testing.T) {
	var st trapStack
	if st.isTop(nil) {
		t.Fatal("nil entry must not be top")
	}

	e1 := st.push()
	if !st.isTop(e1) {
		t.Fatal("expected e1 to be top")
	}
	e2 := st.push()
	if st.isTop(e1) || !st.isTop(e2) {
		t.Fatalf("expected e2 top and e1 not top: isTop(e1)=%v isTop(e2)=%v", st.isTop(e1), st.isTop(e2))
	}
	e3 := st.push()
	if !st.isTop(e3) || st.isTop(e2) || st.isTop(e1) {
		t.Fatal("expected only e3 to be top")
	}

	// Out-of-order removal of middle entry leaves e3 on top.
	st.remove(e2)
	if !st.isTop(e3) || st.isTop(e2) || st.isTop(e1) {
		t.Fatal("expected e3 to remain top after removing e2")
	}
	// Removing e3 promotes e1 back to top.
	st.remove(e3)
	if !st.isTop(e1) {
		t.Fatal("expected e1 to be top after removing e3")
	}
	// Idempotent remove of already-removed entry and nil.
	st.remove(e3)
	st.remove(nil)
	st.remove(e1)
	if st.isTop(e1) {
		t.Fatal("expected empty stack after removing e1")
	}

	// Concurrent push/isTop/remove race check.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				e := st.push()
				_ = st.isTop(e)
				st.remove(e)
			}
		}()
	}
	wg.Wait()
}

func TestSkipLink(t *testing.T) {
	tests := []struct {
		name     string
		targetID string
		label    string
		wantHref string
		wantText string
	}{
		{
			name:     "standard target and label",
			targetID: "main-content",
			label:    "Skip to main",
			wantHref: "#main-content",
			wantText: "Skip to main",
		},
		{
			name:     "strips leading hash and defaults empty label",
			targetID: "#content",
			label:    "",
			wantHref: "#content",
			wantText: "Skip to main content",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			node := SkipLink(tc.targetID, tc.label)
			el, ok := node.(*view.ElementNode)
			if !ok {
				t.Fatalf("got %T, want *view.ElementNode", node)
			}
			if el.Tag != "a" {
				t.Fatalf("tag: got %q, want %q", el.Tag, "a")
			}

			var gotHref, gotData, gotClass, gotText string
			for _, item := range el.Items {
				switch v := item.(type) {
				case view.Attr:
					switch v.Name {
					case "href":
						gotHref = v.Value
					case "data-fw-skip-link":
						gotData = v.Value
					}
				case view.StyleItem:
					gotClass = v.StyleClassName()
				case view.TextNode:
					gotText = v.Content
				}
			}

			if gotHref != tc.wantHref {
				t.Fatalf("href: got %q, want %q", gotHref, tc.wantHref)
			}
			if gotData != "1" {
				t.Fatalf("data-fw-skip-link: got %q, want %q", gotData, "1")
			}
			if gotClass == "" {
				t.Fatal("expected non-empty CSS class from StyleItem")
			}
			if gotText != tc.wantText {
				t.Fatalf("text: got %q, want %q", gotText, tc.wantText)
			}
		})
	}
}

func TestMoveFocusOnRoute(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("native route focus mock requires !wasm")
	}
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	MoveFocusOnRoute(ctx, "#page-title")
	MoveFocusOnRoute(ctx, "")
	MoveFocusOnRoute(context.Background(), "#ignored")

	s := getState(ctx)
	s.mu.Lock()
	got := append([]string(nil), s.routeFocusMoves...)
	s.mu.Unlock()

	want := []string{"#page-title", "main, [role='main'], h1"}
	if len(got) != len(want) {
		t.Fatalf("len: got %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestVisuallyHidden(t *testing.T) {
	item1 := VisuallyHidden()
	item2 := VisuallyHidden()
	if item1 == nil || item2 == nil {
		t.Fatal("expected non-nil VisuallyHidden item")
	}

	node := h.Span(item1, h.T("Screen reader only"))
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("got %T, want *view.ElementNode", node)
	}

	var gotClass string
	var cssRules strings.Builder
	for _, item := range el.Items {
		switch v := item.(type) {
		case view.Attr:
			if v.Name == "style" {
				t.Fatalf("VisuallyHidden must not emit inline style attribute, got style=%q", v.Value)
			}
		case view.StyleItem:
			gotClass = v.StyleClassName()
			for _, e := range v.StyleEntries() {
				cssRules.WriteString(e.CSS)
			}
		}
	}

	if gotClass == "" {
		t.Fatal("expected non-empty scoped CSS class from VisuallyHidden()")
	}
	s2, ok := item2.(view.StyleItem)
	if !ok {
		t.Fatalf("item2 does not implement view.StyleItem: %T", item2)
	}
	if s2.StyleClassName() != gotClass {
		t.Fatalf("expected package-cached class name: got %q, want %q", s2.StyleClassName(), gotClass)
	}

	cssText := cssRules.String()
	wantDecls := []string{
		"position:absolute",
		"width:1px",
		"height:1px",
		"overflow:hidden",
		"white-space:nowrap",
		"clip-path:inset(50%)",
		"border:0",
		"margin:-1px",
		"padding:0",
	}
	for _, decl := range wantDecls {
		if !strings.Contains(cssText, decl) {
			t.Fatalf("VisuallyHidden CSS %q missing %q", cssText, decl)
		}
	}
}

func TestInertRefCounterNestedModals(t *testing.T) {
	type fakeNode struct {
		id         string
		inert      bool
		ariaHidden string
		hasAria    bool
	}
	apply := func(n *fakeNode) {
		n.inert = true
		n.hasAria = true
		n.ariaHidden = "true"
	}
	restore := func(n *fakeNode, snap inertSnapshot) {
		n.inert = snap.wasInert
		n.hasAria = snap.hadAriaHidden
		n.ariaHidden = snap.ariaHidden
	}
	read := func(n *fakeNode) inertSnapshot {
		return inertSnapshot{
			wasInert:      n.inert,
			hadAriaHidden: n.hasAria,
			ariaHidden:    n.ariaHidden,
		}
	}

	c := inertRefCounter[*fakeNode]{equal: func(a, b *fakeNode) bool { return a == b }}

	mainEl := &fakeNode{id: "main", inert: false, hasAria: false}
	asideEl := &fakeNode{id: "aside", inert: false, hasAria: true, ariaHidden: "false"}
	preInert := &fakeNode{id: "pre", inert: true, hasAria: true, ariaHidden: "true"}

	// Outer modal opens -> first acquisition marks nodes and snapshots original state.
	for _, n := range []*fakeNode{mainEl, asideEl, preInert} {
		if _, first := c.acquire(n, read); !first {
			t.Fatalf("outer acquire %s: expected first=true", n.id)
		}
		apply(n)
	}
	if c.activeCount() != 3 {
		t.Fatalf("activeCount after outer open: got %d, want 3", c.activeCount())
	}

	// Inner confirmation modal opens -> increments ref count without overwriting snapshots.
	for _, n := range []*fakeNode{mainEl, asideEl, preInert} {
		if _, first := c.acquire(n, read); first {
			t.Fatalf("inner acquire %s: expected first=false", n.id)
		}
	}

	// Inner modal closes -> nodes MUST stay inert + aria-hidden="true".
	for _, n := range []*fakeNode{mainEl, asideEl, preInert} {
		if _, shouldRestore := c.release(n); shouldRestore {
			t.Fatalf("inner release %s: must not restore while outer modal is open", n.id)
		}
		if !n.inert || !n.hasAria || n.ariaHidden != "true" {
			t.Fatalf("%s lost inert/aria-hidden after inner close: %+v", n.id, n)
		}
	}

	// Outer modal closes -> exact original states restored.
	for _, n := range []*fakeNode{mainEl, asideEl, preInert} {
		snap, shouldRestore := c.release(n)
		if !shouldRestore {
			t.Fatalf("outer release %s: expected restore=true", n.id)
		}
		restore(n, snap)
	}
	if c.activeCount() != 0 {
		t.Fatalf("activeCount after outer close: got %d, want 0", c.activeCount())
	}

	if mainEl.inert || mainEl.hasAria || mainEl.ariaHidden != "" {
		t.Fatalf("mainEl not restored to original state: %+v", mainEl)
	}
	if asideEl.inert || !asideEl.hasAria || asideEl.ariaHidden != "false" {
		t.Fatalf("asideEl not restored to original state: %+v", asideEl)
	}
	if !preInert.inert || !preInert.hasAria || preInert.ariaHidden != "true" {
		t.Fatalf("preInert not restored to original state: %+v", preInert)
	}

	// Double/unknown release is a safe no-op.
	if _, shouldRestore := c.release(mainEl); shouldRestore {
		t.Fatal("extra release must return restore=false")
	}

	// Out-of-order close (outer closes before inner) keeps node inert until both release.
	if _, first := c.acquire(mainEl, read); !first {
		t.Fatal("re-acquire outer: expected first=true")
	}
	apply(mainEl)
	if _, first := c.acquire(mainEl, read); first {
		t.Fatal("re-acquire inner: expected first=false")
	}
	if _, shouldRestore := c.release(mainEl); shouldRestore {
		t.Fatal("out-of-order first release must not restore")
	}
	snap, shouldRestore := c.release(mainEl)
	if !shouldRestore {
		t.Fatal("final release must restore")
	}
	restore(mainEl, snap)
	if mainEl.inert || mainEl.hasAria {
		t.Fatalf("mainEl not restored after out-of-order close: %+v", mainEl)
	}

	// Concurrent acquire/release race check.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				c.acquire(mainEl, read)
				c.release(mainEl)
			}
		}()
	}
	wg.Wait()
	if c.activeCount() != 0 {
		t.Fatalf("activeCount after concurrent test: got %d, want 0", c.activeCount())
	}
}

func TestScrollLockCounterNestedModals(t *testing.T) {
	var c scrollLockCounter
	bodyOverflow := "auto"
	docOverflow := "scroll"

	read := func() scrollLockSnapshot {
		return scrollLockSnapshot{
			bodyOverflow: bodyOverflow,
			docOverflow:  docOverflow,
		}
	}

	// Extra release at zero is a safe no-op.
	if _, restore := c.release(); restore {
		t.Fatal("release at zero count must return false")
	}

	// Outer modal locks scroll.
	snap, first := c.acquire(read)
	if !first {
		t.Fatal("outer acquire: expected first=true")
	}
	if snap.bodyOverflow != "auto" || snap.docOverflow != "scroll" {
		t.Fatalf("unexpected outer snapshot: %+v", snap)
	}
	bodyOverflow = "hidden"
	docOverflow = "hidden"

	// Inner modal acquires scroll lock without overwriting snapshot.
	if _, first := c.acquire(read); first {
		t.Fatal("inner acquire: expected first=false")
	}
	if c.activeCount() != 2 {
		t.Fatalf("activeCount: got %d, want 2", c.activeCount())
	}

	// Inner modal closes -> scroll MUST stay locked.
	if _, restore := c.release(); restore {
		t.Fatal("inner release must not unlock scroll while outer modal is open")
	}
	if bodyOverflow != "hidden" || docOverflow != "hidden" {
		t.Fatalf("scroll unlocked prematurely: body=%q doc=%q", bodyOverflow, docOverflow)
	}

	// Outer modal closes -> exact original overflow values restored.
	restoreSnap, restore := c.release()
	if !restore {
		t.Fatal("outer release: expected restore=true")
	}
	bodyOverflow = restoreSnap.bodyOverflow
	docOverflow = restoreSnap.docOverflow
	if bodyOverflow != "auto" || docOverflow != "scroll" {
		t.Fatalf("overflow not restored: body=%q doc=%q", bodyOverflow, docOverflow)
	}
	if c.activeCount() != 0 {
		t.Fatalf("activeCount after outer release: got %d, want 0", c.activeCount())
	}

	// Subsequent lock captures fresh overflow values.
	bodyOverflow = ""
	docOverflow = "clip"
	if _, first := c.acquire(read); !first {
		t.Fatal("re-acquire: expected first=true")
	}
	bodyOverflow = "hidden"
	docOverflow = "hidden"
	freshSnap, restore := c.release()
	if !restore || freshSnap.bodyOverflow != "" || freshSnap.docOverflow != "clip" {
		t.Fatalf("fresh snapshot mismatch: restore=%v snap=%+v", restore, freshSnap)
	}

	// Concurrent acquire/release race check.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				c.acquire(read)
				c.release()
			}
		}()
	}
	wg.Wait()
	if c.activeCount() != 0 {
		t.Fatalf("activeCount after concurrent test: got %d, want 0", c.activeCount())
	}
}

func TestFocusFirstSafety(t *testing.T) {
	if FocusFirst(nil) {
		t.Fatal("FocusFirst(nil) must return false")
	}
	if FocusFirst(&h.ElRef{}) {
		t.Fatal("FocusFirst(unmounted ElRef) must return false")
	}
}

func TestDialogTrapOptsDefaultsAndOptOuts(t *testing.T) {
	modalFalse := false
	tests := []struct {
		name      string
		opts      DialogOptions
		wantInert bool
		wantLock  bool
	}{
		{
			name:      "zero-value defaults enable inert and scroll lock",
			opts:      DialogOptions{},
			wantInert: true,
			wantLock:  true,
		},
		{
			name:      "DisableInertBackground opts out of inert only",
			opts:      DialogOptions{DisableInertBackground: true},
			wantInert: false,
			wantLock:  true,
		},
		{
			name:      "DisableScrollLock opts out of scroll lock only",
			opts:      DialogOptions{DisableScrollLock: true},
			wantInert: true,
			wantLock:  false,
		},
		{
			name:      "both opt-outs disable inert and scroll lock",
			opts:      DialogOptions{DisableInertBackground: true, DisableScrollLock: true},
			wantInert: false,
			wantLock:  false,
		},
		{
			name:      "non-modal dialog disables inert and scroll lock",
			opts:      DialogOptions{Modal: &modalFalse},
			wantInert: false,
			wantLock:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()

			d := NewDialog(ctx, tc.opts)
			got := d.trapOpts()
			if !got.RestoreFocus {
				t.Fatal("expected RestoreFocus=true")
			}
			if got.InertBackground != tc.wantInert {
				t.Fatalf("InertBackground: got %v, want %v", got.InertBackground, tc.wantInert)
			}
			if got.LockScroll != tc.wantLock {
				t.Fatalf("LockScroll: got %v, want %v", got.LockScroll, tc.wantLock)
			}
		})
	}
}
