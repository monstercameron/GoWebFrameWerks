package a11y

import (
	"context"
	"runtime"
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
