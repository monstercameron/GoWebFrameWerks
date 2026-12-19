package h_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func assertPanicsErrCode(t *testing.T, want errcode.Code, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("got no panic, want panic with code %s", want)
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("panic value got %T (%v), want error with code %s", r, r, want)
		}
		var fe *errcode.Error
		if !errors.As(err, &fe) {
			t.Fatalf("panic error got %T (%v), want *errcode.Error(%s)", err, err, want)
		}
		if fe.Code != want {
			t.Fatalf("panic code got %s, want %s", fe.Code, want)
		}
	}()
	fn()
}

func TestBugfixForSliceReentrantRowsNoDeadlock(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type row struct {
		id  int
		val string
	}
	sig := rx.NewEqual([]row{{1, "a"}, {2, "x"}}, nil)
	reentrantCalls := 0
	var fn *view.ForNode
	fn = h.ForSlice(
		sig.Get,
		func(r row) int { return r.id },
		func(a, b row) bool { return a == b },
		func(rowCtx context.Context, it rx.Read[row], idx rx.Read[int]) h.Node {
			rx.WatchSync(rowCtx, func(tr *rx.Track) {
				v := it.Get(tr)
				_ = idx.Get(tr)
				if v.val == "b" {
					reentrantCalls++
					rows := fn.Rows(rx.Untracked())
					if len(rows) != 2 {
						t.Errorf("re-entrant Rows len got %d, want 2", len(rows))
					}
				}
			})
			return h.T("row")
		},
	).(*view.ForNode)

	for _, r := range fn.Rows(rx.Untracked()) {
		_ = r.Render(ctx)
	}

	// Reorder and update value so both idx.Set and val.Set trigger subscribers.
	sig.Set([]row{{2, "y"}, {1, "b"}})

	done := make(chan struct{})
	go func() {
		defer close(done)
		rows := fn.Rows(rx.Untracked())
		if len(rows) != 2 || rows[0].Key != "2" || rows[1].Key != "1" {
			t.Errorf("Rows after update got %+v, want keys [2, 1]", rows)
		}
	}()

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		t.Fatal("ForSlice.Rows deadlocked on re-entrant subscriber read")
	}

	if reentrantCalls == 0 {
		t.Fatalf("reentrantCalls got %d, want >= 1", reentrantCalls)
	}

	// Concurrent Rows reads must remain race-free and deadlock-free.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				rows := fn.Rows(rx.Untracked())
				if len(rows) != 2 {
					t.Errorf("concurrent Rows len got %d, want 2", len(rows))
				}
			}
		}()
	}
	wg.Wait()
}

func TestBugfixForSliceAtomicValidationBeforeMutation(t *testing.T) {
	if isProdBuild() {
		t.Skip("duplicate-key panic applies to non-production builds")
	}

	type row struct {
		id  int
		val string
	}

	sig := rx.NewEqual([]row{{1, "orig-1"}, {2, "orig-2"}}, nil)
	var (
		row1Val rx.Read[row]
		row1Idx rx.Read[int]
	)
	fn := h.ForSlice(
		sig.Get,
		func(r row) int { return r.id },
		func(a, b row) bool { return a == b },
		func(_ context.Context, it rx.Read[row], idx rx.Read[int]) h.Node {
			if it.Peek().id == 1 {
				row1Val = it
				row1Idx = idx
			}
			return h.T(it.Peek().val)
		},
	).(*view.ForNode)

	for _, r := range fn.Rows(rx.Untracked()) {
		_ = r.Render(context.Background())
	}

	// Duplicate key appears after row 1 (which would also change index and value).
	// Validation must fail atomically before any earlier row signal is mutated.
	sig.Set([]row{{2, "moved"}, {1, "MUTATED"}, {2, "dup"}})
	assertPanicsErrCode(t, errcode.RXDupKey, func() {
		_ = fn.Rows(rx.Untracked())
	})

	if got := row1Val.Peek().val; got != "orig-1" {
		t.Fatalf("row 1 value mutated before duplicate-key panic: got %q, want %q", got, "orig-1")
	}
	if got := row1Idx.Peek(); got != 0 {
		t.Fatalf("row 1 index mutated before duplicate-key panic: got %d, want 0", got)
	}

	// Subsequent valid update must recover cleanly and update row 1.
	sig.Set([]row{{2, "final-2"}, {1, "final-1"}})
	rows := fn.Rows(rx.Untracked())
	if len(rows) != 2 || rows[0].Key != "2" || rows[1].Key != "1" {
		t.Fatalf("recovery Rows got %+v, want keys [2, 1]", rows)
	}
	if got := row1Val.Peek().val; got != "final-1" {
		t.Fatalf("row 1 value after recovery got %q, want %q", got, "final-1")
	}
	if got := row1Idx.Peek(); got != 1 {
		t.Fatalf("row 1 index after recovery got %d, want 1", got)
	}
}

func TestBugfixShortcutPlusParsing(t *testing.T) {
	noop := func(h.Event) {}

	invalidCombos := []string{
		"++",
		" ++ ",
		"+ +",
		"+++",
		"Ctrl+++",
		"Ctrl + + +",
		"Ctrl+",
		"Ctrl+   ",
		"+S",
		"Ctrl+ +S",
	}
	for _, combo := range invalidCombos {
		t.Run("invalid_"+combo, func(t *testing.T) {
			if got := h.Shortcut(combo, noop); got != nil {
				t.Fatalf("Shortcut(%q) got %T, want nil", combo, got)
			}
		})
	}

	validCases := []struct {
		name      string
		combo     string
		ev        view.EventData
		wantMatch bool
	}{
		{
			name:      "plain_plus",
			combo:     "+",
			ev:        view.EventData{Key: "+"},
			wantMatch: true,
		},
		{
			name:      "ctrl_plus_compact",
			combo:     "Ctrl++",
			ev:        view.EventData{Key: "+", CtrlKey: true},
			wantMatch: true,
		},
		{
			name:      "ctrl_plus_spaced",
			combo:     "Ctrl + +",
			ev:        view.EventData{Key: "+", CtrlKey: true},
			wantMatch: true,
		},
		{
			name:      "ctrl_plus_spaced_rejects_unmodified",
			combo:     "Ctrl + +",
			ev:        view.EventData{Key: "+"},
			wantMatch: false,
		},
		{
			name:      "mod_shift_plus_spaced",
			combo:     "Mod + Shift + +",
			ev:        view.EventData{Key: "+", MetaKey: true, ShiftKey: true},
			wantMatch: true,
		},
		{
			name:      "mod_shift_plus_spaced_requires_shift",
			combo:     "Mod + Shift + +",
			ev:        view.EventData{Key: "+", MetaKey: true, ShiftKey: false},
			wantMatch: false,
		},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			called := 0
			item := h.Shortcut(tc.combo, func(h.Event) { called++ })
			gh, ok := item.(view.GlobalEventHandler)
			if !ok {
				t.Fatalf("Shortcut(%q) got %T, want view.GlobalEventHandler", tc.combo, item)
			}
			gh.Handler.Fn(tc.ev)
			if (called == 1) != tc.wantMatch {
				t.Fatalf("Shortcut(%q) called got %d, wantMatch %v", tc.combo, called, tc.wantMatch)
			}
		})
	}
}

func TestBugfixSVGAnimValuesPerItemSanitization(t *testing.T) {
	cases := []struct {
		name     string
		attrName string
		raw      string
		want     string
	}{
		{
			name:     "leading_space_data_preserves_later_safe_item",
			attrName: "values",
			raw:      "  DaTa:text/html,x ; 1",
			want:     "about:blank; 1",
		},
		{
			name:     "leading_javascript_preserves_later_safe_items",
			attrName: "values",
			raw:      "javascript:alert(1); 0; 10",
			want:     "about:blank; 0; 10",
		},
		{
			name:     "multiple_unsafe_items_all_neutralized",
			attrName: "values",
			raw:      "javascript:a(); ok; vb\rscript:b(); data:text/html,x",
			want:     "about:blank; ok; about:blank; about:blank",
		},
		{
			name:     "middle_unsafe_item_neutralized",
			attrName: "values",
			raw:      "0; javascript:alert(1); 10",
			want:     "0; about:blank; 10",
		},
		{
			name:     "all_safe_preserves_original_spacing",
			attrName: "values",
			raw:      "0;1;  2",
			want:     "0;1;  2",
		},
		{
			name:     "single_unsafe_without_semicolon",
			attrName: "values",
			raw:      "java\x00\tscript:alert(1)",
			want:     "about:blank",
		},
		{
			name:     "from_attribute_with_semicolon_collapsed",
			attrName: "from",
			raw:      "javascript:alert(1); 1",
			want:     "about:blank",
		},
	}

	for _, tc := range cases {
		t.Run("static_"+tc.name, func(t *testing.T) {
			a, ok := h.Attr(tc.attrName, tc.raw).(view.Attr)
			if !ok {
				t.Fatalf("Attr(%q, %q) got %T, want view.Attr", tc.attrName, tc.raw, a)
			}
			if a.Value != tc.want {
				t.Fatalf("Attr(%q, %q) got %q, want %q", tc.attrName, tc.raw, a.Value, tc.want)
			}
		})
		t.Run("bound_"+tc.name, func(t *testing.T) {
			da, ok := h.BindAttr(tc.attrName, func(*rx.Track) string { return tc.raw }).(view.DynamicAttr)
			if !ok {
				t.Fatalf("BindAttr(%q) got %T, want view.DynamicAttr", tc.attrName, da)
			}
			if got := da.Eval(rx.Untracked()); got != tc.want {
				t.Fatalf("BindAttr(%q, %q) got %q, want %q", tc.attrName, tc.raw, got, tc.want)
			}
		})
	}
}

func TestBugfixImageFormatsAndBlurSubtypes(t *testing.T) {
	// Malformed formats such as "..", "..avif", "+xml", "-webp" must be rejected
	// and never emit <picture> or invalid <source type="image/.">.
	node := h.Image(
		"/img/hero.jpg",
		"Hero",
		h.ImageFormats("..", "...", "..avif", "+xml", "-webp"),
	)
	el, ok := node.(*view.ElementNode)
	if !ok || el.Tag != "img" {
		t.Fatalf("Image with only malformed formats got <%v>, want <img> fallback", node)
	}

	// Malformed data:image/ blur placeholders whose subtype starts with non-alphanumeric
	// characters (RFC 6838 §4.2) must be rejected.
	for _, bad := range []string{
		"data:image/.,AAAA",
		"data:image/..,AAAA",
		"data:image/+xml,AAAA",
		"data:image/-png,AAAA",
		"data:image/_png,AAAA",
	} {
		n := h.Image("/img/ok.jpg", "Ok", h.ImageBlurPlaceholder(bad)).(*view.ElementNode)
		if _, hasBlur := elemAttrs(n)["data-fw-blur"]; hasBlur {
			t.Errorf("ImageBlurPlaceholder(%q) was accepted, want rejected", bad)
		}
	}
}

func BenchmarkForSliceReconcile(b *testing.B) {
	type item struct {
		id  int
		val int
	}
	for _, size := range []int{8, 100} {
		name := "8rows"
		if size == 100 {
			name = "100rows"
		}
		b.Run(name, func(b *testing.B) {
			s1 := make([]item, size)
			s2 := make([]item, size)
			for i := range size {
				s1[i] = item{id: i, val: i}
				s2[i] = item{id: i, val: i + 1}
			}
			sig := rx.NewEqual(s1, nil)
			fn := h.ForSlice(
				sig.Get,
				func(it item) int { return it.id },
				func(a, b item) bool { return a == b },
				func(_ context.Context, it rx.Read[item], _ rx.Read[int]) h.Node {
					return h.Int(it.Peek().val)
				},
			).(*view.ForNode)
			_ = fn.Rows(rx.Untracked())

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; b.Loop(); i++ {
				if i&1 == 0 {
					sig.Set(s2)
				} else {
					sig.Set(s1)
				}
				_ = fn.Rows(rx.Untracked())
			}
		})
	}
}
