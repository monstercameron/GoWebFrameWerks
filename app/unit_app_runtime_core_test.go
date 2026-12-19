//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/fwerr"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

var unitExposeNSSeq atomic.Uint64

func TestUnitAppRuntimeExposeEdgeCases(t *testing.T) {
	t.Run("expose_nil_ctx_precancelled_disposed_and_double_release", func(t *testing.T) {
		name := "__fw_unit_expose_lifecycle_" + strconv.FormatUint(unitExposeNSSeq.Add(1), 10)
		rel := Expose(nil, name, func(_ []any) any { return "ok" })
		if _, ok := interop.JSGlobal(name); !ok {
			t.Fatalf("expected global %q registered with nil ctx", name)
		}
		rel()
		rel()
		if _, ok := interop.JSGlobal(name); ok {
			t.Fatalf("expected global %q removed after release", name)
		}

		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		Expose(cancelled, name, func(_ []any) any { return "no" })()
		if _, ok := interop.JSGlobal(name); ok {
			t.Fatalf("Expose on pre-cancelled ctx registered %q", name)
		}

		ctx, owner := rx.NewRootContext(context.Background())
		owner.Dispose()
		Expose(ctx, name, func(_ []any) any { return "no" })()
		if _, ok := interop.JSGlobal(name); ok {
			t.Fatalf("Expose on disposed owner registered %q", name)
		}
	})

	t.Run("expose_namespace_all_signatures_and_typed_nils", func(t *testing.T) {
		ns := "__fw_unit_ns_sigs_" + strconv.FormatUint(unitExposeNSSeq.Add(1), 10)
		ctx, owner := rx.NewRootContext(context.Background())
		t.Cleanup(owner.Dispose)

		// Empty args & nil values & all typed-nil signatures must be no-ops.
		ExposeNamespace(ctx, "", "a", func() {})()
		ExposeNamespace(ctx, ns, "", func() {})()
		ExposeNamespace(ctx, ns, "untypedNil", nil)()
		var f1 func([]any) any
		var f2 func(any, []any) any
		var f3 func([]any)
		var f4 func() any
		var f5 func()
		ExposeNamespace(ctx, ns, "nil1", f1)()
		ExposeNamespace(ctx, ns, "nil2", f2)()
		ExposeNamespace(ctx, ns, "nil3", f3)()
		ExposeNamespace(ctx, ns, "nil4", f4)()
		ExposeNamespace(ctx, ns, "nil5", f5)()
		if _, exists := interop.JSGlobal(ns); exists {
			t.Fatalf("typed-nil/empty calls created namespace %q", ns)
		}

		// Valid calls for all 5 callback signatures plus a non-func value.
		var sideEffect atomic.Int32
		rel1 := ExposeNamespace(ctx, ns, "s1", func(args []any) any { return len(args) })
		rel2 := ExposeNamespace(ctx, ns, "s2", func(this any, args []any) any { return this })
		rel3 := ExposeNamespace(ctx, ns, "s3", func(args []any) { sideEffect.Add(int32(len(args))) })
		rel4 := ExposeNamespace(ctx, ns, "s4", func() any { return "f4" })
		rel5 := ExposeNamespace(ctx, ns, "s5", func() { sideEffect.Add(10) })
		relVal := ExposeNamespace(ctx, ns, "ver", "1.0")
		t.Cleanup(func() {
			rel1()
			rel2()
			rel3()
			rel4()
			rel5()
			relVal()
		})

		m := mustMockMap(t, ns)
		if got := m["s1"].(func(any, []any) any)(nil, []any{1, 2}); got != 2 {
			t.Errorf("s1 returned %v, want 2", got)
		}
		if got := m["s2"].(func(any, []any) any)("self", nil); got != "self" {
			t.Errorf("s2 returned %v, want self", got)
		}
		m["s3"].(func(any, []any) any)(nil, []any{"x", "y", "z"})
		if got := m["s4"].(func(any, []any) any)(nil, nil); got != "f4" {
			t.Errorf("s4 returned %v, want f4", got)
		}
		m["s5"].(func(any, []any) any)(nil, nil)
		if sideEffect.Load() != 13 {
			t.Errorf("sideEffect = %d, want 13", sideEffect.Load())
		}
		if m["ver"] != "1.0" {
			t.Errorf("ver = %v, want 1.0", m["ver"])
		}

		// Re-registering s4: old release must not clobber newer registration.
		rel4New := ExposeNamespace(ctx, ns, "s4", func() any { return "f4-new" })
		t.Cleanup(rel4New)
		rel4()
		rel4()
		m = mustMockMap(t, ns)
		if got := m["s4"].(func(any, []any) any)(nil, nil); got != "f4-new" {
			t.Errorf("s4 after stale release = %v, want f4-new", got)
		}
	})

	t.Run("expose_namespace_precancelled_and_concurrent_cleanup", func(t *testing.T) {
		ns := "__fw_unit_ns_cancel_" + strconv.FormatUint(unitExposeNSSeq.Add(1), 10)
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		ExposeNamespace(cancelled, ns, "nope", func() {})()
		if _, exists := interop.JSGlobal(ns); exists {
			t.Fatalf("ExposeNamespace on cancelled ctx created %q", ns)
		}

		synctest.Test(t, func(t *testing.T) {
			base, cancel2 := context.WithCancel(context.Background())
			ctx, owner := rx.NewRootContext(base)
			var wg sync.WaitGroup
			rel := ExposeNamespace(ctx, ns, "race", func() any { return 1 })
			wg.Add(3)
			go func() { defer wg.Done(); cancel2() }()
			go func() { defer wg.Done(); owner.Dispose() }()
			go func() { defer wg.Done(); rel() }()
			wg.Wait()
			synctest.Wait()
			if _, exists := exposedEntry(t, ns+".race"); exists {
				t.Errorf("mirror %s.race remained after concurrent cancel/dispose/release", ns)
			}
		})
	})
}

func TestUnitAppRuntimeStrictModeEdgeCases(t *testing.T) {
	t.Run("nil_render_and_nil_ctx_and_empty_name", func(t *testing.T) {
		node, rep := StrictModeProbe(nil, "NilComp", nil, StrictModeOptions{EnabledInProd: true})
		if node != nil || !rep.Passed || rep.Component != "NilComp" {
			t.Errorf("nil render = (%v, %+v), want (nil, Passed=true)", node, rep)
		}
		if StrictModeWrap("NilWrap", nil, StrictModeOptions{EnabledInProd: true}) != nil {
			t.Error("StrictModeWrap(nil) != nil, want nil")
		}

		var pass int
		_, rep2 := StrictModeProbe(nil, "", func(context.Context) h.Node {
			pass++
			if pass == 1 {
				return h.Div()
			}
			return h.Span()
		}, StrictModeOptions{EnabledInProd: true})
		if rep2.Passed || !strings.HasPrefix(rep2.Issues[0], "strict-mode: ") {
			t.Errorf("empty component label report = %+v, want prefix 'strict-mode: '", rep2)
		}
	})

	t.Run("merge_options_and_dual_panic_no_false_impure", func(t *testing.T) {
		var got StrictModeReport
		var pass int
		_, rep := StrictModeProbe(context.Background(), "DualPanic", func(c context.Context) h.Node {
			pass++
			if pass == 1 {
				rx.OnCleanup(c, func() { panic(errors.New("cleanup err")) })
				panic(42)
			}
			return h.Div()
		},
			StrictModeOptions{EnabledInProd: true},
			StrictModeOptions{OnIssue: func(r StrictModeReport) { got = r }},
		)
		if rep.Passed || got.Passed || len(rep.Issues) != 2 {
			t.Fatalf("dual panic report = %+v, want 2 issues (render + cleanup)", rep)
		}
		joined := strings.Join(rep.Issues, " | ")
		if strings.Contains(joined, "impure render") {
			t.Errorf("should not report impure render when probe panicked: %v", rep.Issues)
		}
		if !strings.Contains(joined, "42") || !strings.Contains(joined, "cleanup err") {
			t.Errorf("missing formatted panic details: %v", rep.Issues)
		}
	})

	t.Run("format_panic_value_all_branches", func(t *testing.T) {
		var nilErr error
		tests := []struct {
			name string
			in   any
			want string
		}{
			{"error", errors.New("boom"), "boom"},
			{"nil_interface", nilErr, "non-string panic value"},
			{"typed_nil_error", (*PanicError)(nil), ""},
			{"string", "oops", "oops"},
			{"int", 7, "7"},
			{"struct", struct{}{}, "non-string panic value"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := formatPanicValue(tc.in); got != tc.want {
					t.Errorf("formatPanicValue(%#v) = %q, want %q", tc.in, got, tc.want)
				}
			})
		}
	})

	t.Run("node_signature_all_node_types_and_fragment_truncation", func(t *testing.T) {
		var nilEl *view.ElementNode
		var nilText *view.TextNode
		var nilRaw *view.RawHTMLNode
		var nilPortal *view.PortalNode
		var nilSlot *view.PortalSlotNode
		var nilFrag *view.FragmentNode
		var nilNone *view.NoneNode

		tests := []struct {
			name string
			node h.Node
			want string
		}{
			{"nil", nil, "nil"},
			{"none_val", view.NoneNode{}, "none"},
			{"none_ptr", nilNone, "none"},
			{"el_nil", nilEl, "element:nil"},
			{"el_div", &view.ElementNode{Tag: "div"}, "element:div"},
			{"text_val", view.TextNode{Content: "a"}, "text"},
			{"text_nil", nilText, "text:nil"},
			{"text_ptr", &view.TextNode{Content: "a"}, "text"},
			{"raw_val", view.RawHTMLNode{}, "rawhtml"},
			{"raw_nil", nilRaw, "rawhtml:nil"},
			{"raw_ptr", &view.RawHTMLNode{}, "rawhtml"},
			{"bind_text", &view.BindTextNode{}, "bindtext"},
			{"bind_int", &view.BindIntNode{}, "bindint"},
			{"cond", &view.CondNode{}, "cond"},
			{"switch", &view.SwitchNode{}, "switch"},
			{"for", &view.ForNode{}, "for"},
			{"await", &view.AwaitNode{}, "await"},
			{"suspense", &view.SuspenseNode{}, "suspense"},
			{"error_boundary", &view.ErrorBoundaryNode{}, "errorboundary"},
			{"portal_nil", nilPortal, "portal:nil"},
			{"portal_ptr", &view.PortalNode{TargetSelector: "#modal"}, "portal:#modal"},
			{"slot_nil", nilSlot, "portalslot:nil"},
			{"slot_ptr", &view.PortalSlotNode{ID: "s1"}, "portalslot:s1"},
			{"frag_nil", nilFrag, "fragment:0"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := nodeSignature(tc.node); got != tc.want {
					t.Errorf("nodeSignature = %q, want %q", got, tc.want)
				}
			})
		}

		// Fragment with 18 items truncates signature at 16 children.
		items := make([]view.Item, 18)
		for i := range items {
			items[i] = &view.ElementNode{Tag: "li"}
		}
		sig1 := nodeSignature(&view.FragmentNode{Items: items})
		items[17] = &view.ElementNode{Tag: "p"}
		sig2 := nodeSignature(&view.FragmentNode{Items: items})
		if sig1 != sig2 || !strings.HasPrefix(sig1, "fragment:18,") {
			t.Errorf("fragment >16 signature mismatch: sig1=%q sig2=%q", sig1, sig2)
		}
	})
}

func TestUnitAppRuntimeInvariantEdgeCases(t *testing.T) {
	t.Run("nil_ctx_empty_name_duplicates_and_order", func(t *testing.T) {
		if msg := runInvariantCheck(nil); msg != "" {
			t.Errorf("runInvariantCheck(nil) = %q, want empty", msg)
		}
		u1 := Invariant(nil, "dup", func() error { return errors.New("first") })
		u2 := Invariant(context.Background(), "dup", func() error { return errors.New("second") })
		u3 := Invariant(context.Background(), "", func() error { return nil })
		t.Cleanup(func() { u1(); u2(); u3() })

		fails := CheckInvariants()
		if len(fails) != 2 || fails[0].Err != "first" || fails[1].Err != "second" {
			t.Fatalf("CheckInvariants = %+v, want [first second]", fails)
		}
		u1()
		u1()
		fails2 := CheckInvariants()
		if len(fails2) != 1 || fails2[0].Err != "second" {
			t.Fatalf("after removing first dup = %+v, want [second]", fails2)
		}
	})

	t.Run("typed_nil_error_panic_formatting", func(t *testing.T) {
		if got := formatInvariantPanic((*PanicError)(nil)); got != "panic: " {
			// NOTE: (*PanicError)(nil).Error() returns "".
			t.Errorf("formatInvariantPanic(typed nil *PanicError) = %q, want %q", got, "panic: ")
		}
		if got := formatInvariantPanic(error(nil)); got != "panic recovered" {
			t.Errorf("formatInvariantPanic(nil error interface) = %q, want %q", got, "panic recovered")
		}
	})

	t.Run("synctest_ctx_cancel_unregisters", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			Invariant(ctx, "ephemeral", func() error { return errors.New("active") })
			if got := CheckInvariants(); len(got) != 1 {
				t.Fatalf("before cancel len = %d, want 1", len(got))
			}
			cancel()
			synctest.Wait()
			if got := CheckInvariants(); got != nil {
				t.Fatalf("after cancel = %+v, want nil", got)
			}
		})
	})
}

func TestUnitAppRuntimeErrCodeEdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode string
		checkIs  string
		wantIs   bool
	}{
		{"nil_error", nil, "", string(errcode.ConcPanic), false},
		{"plain_error", errors.New("plain"), "", string(errcode.ConcPanic), false},
		{"empty_code_query", errcode.New(errcode.ConcPanic, "boom", nil), string(errcode.ConcPanic), "", false},
		{"deep_wrap", fmt.Errorf("outer: %w", fmt.Errorf("mid: %w", fwerr.New("CUSTOM-1", "inner", nil))), "CUSTOM-1", "CUSTOM-1", true},
		{"joined_errors", errors.Join(errors.New("a"), fwerr.New("JOIN-1", "j1", nil), fwerr.New("JOIN-2", "j2", nil)), "JOIN-1", "JOIN-2", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CodeOf(tc.err); got != tc.wantCode {
				t.Errorf("CodeOf = %q, want %q", got, tc.wantCode)
			}
			if got := IsCode(tc.err, tc.checkIs); got != tc.wantIs {
				t.Errorf("IsCode(%q) = %v, want %v", tc.checkIs, got, tc.wantIs)
			}
		})
	}
}

func TestUnitAppRuntimeEnhanceEdgeCases(t *testing.T) {
	t.Run("guard_clauses_and_nil_handles_and_nil_opt", func(t *testing.T) {
		ctx := WithEnhanceRoot(context.Background(), fakeEnhanceRoot{
			handles: map[string][]view.ElementHandle{".mix": {nil, newFakeEnhanceHandle(map[string]string{"data-id": "ok"}), nil}},
		})
		if n, d := Enhance(ctx, "", func(context.Context, *h.ElRef) {}); n != 0 {
			d()
			t.Errorf("empty selector count = %d, want 0", n)
		}
		if n, d := Enhance(ctx, ".mix", nil); n != 0 {
			d()
			t.Errorf("nil fn count = %d, want 0", n)
		}
		if n, d := Enhance(nil, ".mix", func(context.Context, *h.ElRef) {}); n != 0 {
			d()
			t.Errorf("nil ctx count = %d, want 0", n)
		}
		if n, d := Enhance(ctx, ".empty", func(context.Context, *h.ElRef) {}); n != 0 {
			d()
			t.Errorf("empty match count = %d, want 0", n)
		}

		var got []string
		n, d := Enhance(ctx, ".mix", func(_ context.Context, el *h.ElRef) {
			got = append(got, el.Data("id"))
		}, nil)
		t.Cleanup(d)
		if n != 1 || len(got) != 1 || got[0] != "ok" {
			t.Errorf("mixed nil handles got n=%d ids=%v, want 1 [ok]", n, got)
		}
		d()
		d() // idempotent double dispose
	})

	t.Run("default_interaction_events_and_empty_skipped", func(t *testing.T) {
		cfg := buildEnhanceConfig([]EnhanceOption{EnhanceOnInteraction(), EnhanceOnInteraction("", "keydown", "")})
		want := []string{"click", "focusin", "pointerdown", "keydown"}
		if len(cfg.interactionEvents) != len(want) {
			t.Fatalf("interactionEvents = %v, want %v", cfg.interactionEvents, want)
		}
		for i := range want {
			if cfg.interactionEvents[i] != want[i] {
				t.Errorf("event[%d] = %q, want %q", i, cfg.interactionEvents[i], want[i])
			}
		}

		h1 := newFakeEnhanceHandle(map[string]string{"data-id": "d1"})
		ctx := WithEnhanceRoot(context.Background(), fakeEnhanceRoot{
			handles: map[string][]view.ElementHandle{".def": {h1}},
		})
		var activations int
		_, d := Enhance(ctx, ".def", func(context.Context, *h.ElRef) {
			activations++
		}, EnhanceOnInteraction())
		t.Cleanup(d)
		h1.trigger("pointerdown")
		h1.trigger("click")
		h1.trigger("focusin")
		if activations != 1 {
			t.Errorf("activations = %d, want 1 (listeners detached on first activation)", activations)
		}
		// Verify other listeners were cleared.
		for ev, list := range h1.listeners {
			for i, fn := range list {
				if fn != nil {
					t.Errorf("listener %s[%d] not detached after activation", ev, i)
				}
			}
		}
	})

	t.Run("parent_owner_disposal_and_reentrant_dispose", func(t *testing.T) {
		h1 := newFakeEnhanceHandle(map[string]string{"data-id": "p1"})
		baseCtx, parentOwner := rx.NewRootContext(context.Background())
		ctx := WithEnhanceRoot(baseCtx, fakeEnhanceRoot{
			handles: map[string][]view.ElementHandle{".p": {h1}},
		})

		var ran bool
		_, _ = Enhance(ctx, ".p", func(context.Context, *h.ElRef) { ran = true }, EnhanceOnInteraction("click"))
		parentOwner.Dispose()
		h1.trigger("click")
		if ran {
			t.Fatal("lazy enhance activated after parent owner disposal")
		}

		// Re-entrant dispose inside lazy enhance callback.
		h2 := newFakeEnhanceHandle(map[string]string{"data-id": "r1"})
		ctx2 := WithEnhanceRoot(context.Background(), fakeEnhanceRoot{
			handles: map[string][]view.ElementHandle{".r": {h2}},
		})
		var dispose func()
		var cleaned bool
		_, dispose = Enhance(ctx2, ".r", func(elCtx context.Context, _ *h.ElRef) {
			rx.OnCleanup(elCtx, func() { cleaned = true })
			dispose()
		}, EnhanceOnInteraction("click"))
		h2.trigger("click")
		if !cleaned {
			t.Error("expected cleanup to run when enhance callback disposed itself")
		}
	})
}
