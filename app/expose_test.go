//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func exposedEntry(t *testing.T, name string) (any, bool) {
	t.Helper()
	raw, ok := interop.JSGlobal("__FW_EXPOSED__")
	if !ok {
		return nil, false
	}
	m, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("__FW_EXPOSED__ has unexpected type %T, want map[string]any", raw)
	}
	v, exists := m[name]
	return v, exists
}

func TestIsReservedWindowName(t *testing.T) {
	reserved := []string{
		"status", "name", "clear", "close", "focus", "blur", "print", "open",
		"stop", "find", "alert", "confirm", "prompt",
		"scroll", "scrollTo", "scrollBy",
		"resizeTo", "resizeBy", "moveTo", "moveBy",
		"location", "document", "history", "navigator", "screen", "performance",
		"console", "localStorage", "sessionStorage", "indexedDB", "crypto", "fetch",
		"setTimeout", "setInterval", "clearTimeout", "clearInterval",
		"requestAnimationFrame", "cancelAnimationFrame",
		"postMessage", "atob", "btoa",
		"parent", "top", "self", "window", "frames", "length", "closed", "opener",
	}
	for _, name := range reserved {
		if !isReservedWindowName(name) {
			t.Errorf("isReservedWindowName(%q) = false, want true", name)
		}
	}

	safe := []string{"", "__APP__", "tracker", "fwStressStatus", "myClear", "statusBar", "Status"}
	for _, name := range safe {
		if isReservedWindowName(name) {
			t.Errorf("isReservedWindowName(%q) = true, want false", name)
		}
	}
}

func TestExposeCollisionProtectionAndLifecycle(t *testing.T) {
	t.Run("non_reserved_registers_global_and_exposed", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		const name = "__fw_app_expose_safe__"
		rel := Expose(ctx, name, func(args []any) any {
			return "hi:" + args[0].(string)
		})

		rawGlobal, ok := interop.JSGlobal(name)
		if !ok {
			t.Fatalf("expected global %q registered", name)
		}
		rawExp, ok := exposedEntry(t, name)
		if !ok {
			t.Fatalf("expected __FW_EXPOSED__[%q] registered", name)
		}
		if got := rawGlobal.(func(any, []any) any)(nil, []any{"go"}); got != "hi:go" {
			t.Fatalf("global call = %v, want hi:go", got)
		}
		if got := rawExp.(func(any, []any) any)(nil, []any{"exp"}); got != "hi:exp" {
			t.Fatalf("exposed call = %v, want hi:exp", got)
		}

		// Re-exposing our own name updates cleanly and old release must not clobber.
		rel2 := Expose(ctx, name, func(_ []any) any { return "v2" })
		rel()
		rawGlobal2, ok := interop.JSGlobal(name)
		if !ok {
			t.Fatalf("old release clobbered active global %q", name)
		}
		if got := rawGlobal2.(func(any, []any) any)(nil, nil); got != "v2" {
			t.Fatalf("active global returned %v, want v2", got)
		}
		rawExp2, ok := exposedEntry(t, name)
		if !ok {
			t.Fatalf("old release clobbered active __FW_EXPOSED__[%q]", name)
		}
		if got := rawExp2.(func(any, []any) any)(nil, nil); got != "v2" {
			t.Fatalf("active exposed returned %v, want v2", got)
		}

		rel2()
		if _, exists := interop.JSGlobal(name); exists {
			t.Fatalf("expected global %q removed after release", name)
		}
		if _, exists := exposedEntry(t, name); exists {
			t.Fatalf("expected __FW_EXPOSED__[%q] removed after release", name)
		}
	})

	t.Run("reserved_name_never_clobbers_window", func(t *testing.T) {
		restore := interop.SetMockGlobal("status", "browser-status")
		defer restore()

		ctx, owner := rx.NewRootContext(context.Background())
		var caught error
		owner.SetErrorHandler(func(err error) bool {
			caught = err
			return true
		})

		rel := Expose(ctx, "status", func(args []any) any {
			if len(args) > 0 && args[0] == "panic" {
				panic("status-boom")
			}
			return "app-status"
		})
		defer rel()

		// window.status must stay untouched.
		g, ok := interop.JSGlobal("status")
		if !ok || g != "browser-status" {
			t.Fatalf("window.status was clobbered: got (%v, %v), want browser-status", g, ok)
		}

		// __FW_EXPOSED__["status"] must work and be panic-contained.
		exp, ok := exposedEntry(t, "status")
		if !ok {
			t.Fatal("expected __FW_EXPOSED__[\"status\"] registered")
		}
		cb := exp.(func(any, []any) any)
		if got := cb(nil, nil); got != "app-status" {
			t.Fatalf("exposed status returned %v, want app-status", got)
		}
		if got := cb(nil, []any{"panic"}); got != nil {
			t.Fatalf("panicking exposed status returned %v, want nil", got)
		}
		var pe *interop.PanicError
		if !errors.As(caught, &pe) || pe.Value != "status-boom" {
			t.Fatalf("expected PanicError('status-boom'), got %v", caught)
		}

		owner.Dispose()
		if _, exists := exposedEntry(t, "status"); exists {
			t.Fatal("expected __FW_EXPOSED__[\"status\"] removed on owner.Dispose()")
		}
		if got := cb(nil, nil); got != nil {
			t.Fatalf("expected released callback to return nil, got %v", got)
		}
	})

	t.Run("existing_non_reserved_global_never_clobbered", func(t *testing.T) {
		const name = "__fw_app_preexisting__"
		restore := interop.SetMockGlobal(name, "existing-value")
		defer restore()

		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		rel := Expose(ctx, name, func(_ []any) any { return "replacement" })

		g, ok := interop.JSGlobal(name)
		if !ok || g != "existing-value" {
			t.Fatalf("existing global %q was clobbered: got (%v, %v)", name, g, ok)
		}
		exp, ok := exposedEntry(t, name)
		if !ok {
			t.Fatalf("expected __FW_EXPOSED__[%q] registered", name)
		}
		if got := exp.(func(any, []any) any)(nil, nil); got != "replacement" {
			t.Fatalf("exposed callback returned %v, want replacement", got)
		}

		rel()
		if _, exists := exposedEntry(t, name); exists {
			t.Fatalf("expected __FW_EXPOSED__[%q] removed after release", name)
		}
		if g2, ok2 := interop.JSGlobal(name); !ok2 || g2 != "existing-value" {
			t.Fatalf("existing global %q altered after release: (%v, %v)", name, g2, ok2)
		}
	})

	t.Run("empty_name_and_nil_fn_noop", func(t *testing.T) {
		Expose(context.Background(), "", func(_ []any) any { return 1 })()
		Expose(context.Background(), "__fw_app_nil__", nil)()
		if _, ok := interop.JSGlobal("__fw_app_nil__"); ok {
			t.Fatal("nil fn must not register global")
		}
		if _, ok := exposedEntry(t, "__fw_app_nil__"); ok {
			t.Fatal("nil fn must not register __FW_EXPOSED__ entry")
		}
	})
}

func TestExposeNamespace(t *testing.T) {
	t.Run("creates_reuses_mirrors_and_cleans_up", func(t *testing.T) {
		const ns = "__fw_app_ns_tracker__"
		restore := interop.SetMockGlobal(ns, map[string]any{"version": 1})
		defer restore()

		ctx, owner := rx.NewRootContext(context.Background())
		relStatus := ExposeNamespace(ctx, ns, "status", func(_ []any) any { return "ok" })
		relClear := ExposeNamespace(ctx, ns, "clear", func() string { return "noop" })
		// Use a recognized signature for clear as well.
		relClear()
		relClear = ExposeNamespace(ctx, ns, "clear", func() any { return "cleared" })

		// Typed nil function must be a no-op.
		var nilFn func([]any) any
		ExposeNamespace(ctx, ns, "typedNil", nilFn)()

		nsRaw, ok := interop.JSGlobal(ns)
		if !ok {
			t.Fatalf("expected namespace %q present", ns)
		}
		nsMap := nsRaw.(map[string]any)
		if nsMap["version"] != 1 {
			t.Fatalf("pre-existing namespace field lost: %+v", nsMap)
		}
		if _, hasNil := nsMap["typedNil"]; hasNil {
			t.Fatal("typed nil function must not be registered")
		}
		if got := nsMap["status"].(func(any, []any) any)(nil, nil); got != "ok" {
			t.Fatalf("ns.status returned %v, want ok", got)
		}
		if got := nsMap["clear"].(func(any, []any) any)(nil, nil); got != "cleared" {
			t.Fatalf("ns.clear returned %v, want cleared", got)
		}

		expStatus, ok := exposedEntry(t, ns+".status")
		if !ok || expStatus.(func(any, []any) any)(nil, nil) != "ok" {
			t.Fatalf("missing or wrong __FW_EXPOSED__[%q]", ns+".status")
		}
		expClear, ok := exposedEntry(t, ns+".clear")
		if !ok || expClear.(func(any, []any) any)(nil, nil) != "cleared" {
			t.Fatalf("missing or wrong __FW_EXPOSED__[%q]", ns+".clear")
		}

		// Manual release removes only that member.
		relStatus()
		nsMap = mustMockMap(t, ns)
		if _, exists := nsMap["status"]; exists {
			t.Fatal("expected ns.status deleted after release")
		}
		if _, exists := nsMap["clear"]; !exists {
			t.Fatal("expected ns.clear preserved after releasing status")
		}
		if nsMap["version"] != 1 {
			t.Fatal("expected pre-existing ns.version preserved after releasing status")
		}
		if _, exists := exposedEntry(t, ns+".status"); exists {
			t.Fatal("expected __FW_EXPOSED__ mirror for status deleted")
		}

		// Owner disposal removes remaining member.
		owner.Dispose()
		nsMap = mustMockMap(t, ns)
		if _, exists := nsMap["clear"]; exists {
			t.Fatal("expected ns.clear deleted after owner.Dispose()")
		}
		if _, exists := exposedEntry(t, ns+".clear"); exists {
			t.Fatal("expected __FW_EXPOSED__ mirror for clear deleted after owner.Dispose()")
		}
		_ = relClear
	})

	t.Run("reserved_namespace_only_mirrors_to_exposed", func(t *testing.T) {
		restore := interop.SetMockGlobal("location", "browser-location")
		defer restore()

		ctx, cancel := context.WithCancel(context.Background())
		_ = ExposeNamespace(ctx, "location", "status", func() any { return "safe" })

		g, ok := interop.JSGlobal("location")
		if !ok || g != "browser-location" {
			t.Fatalf("reserved global location was modified: (%v, %v)", g, ok)
		}
		exp, ok := exposedEntry(t, "location.status")
		if !ok || exp.(func(any, []any) any)(nil, nil) != "safe" {
			t.Fatal("expected __FW_EXPOSED__[\"location.status\"] registered")
		}

		cancel()
		deadline := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(deadline) {
			if _, exists := exposedEntry(t, "location.status"); !exists {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("expected __FW_EXPOSED__[\"location.status\"] removed on ctx cancel")
	})

	t.Run("non_map_namespace_not_clobbered", func(t *testing.T) {
		const ns = "__fw_app_ns_primitive__"
		restore := interop.SetMockGlobal(ns, 123)
		defer restore()

		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		rel := ExposeNamespace(ctx, ns, "ping", func() any { return "pong" })
		defer rel()

		if g, ok := interop.JSGlobal(ns); !ok || g != 123 {
			t.Fatalf("primitive global %q was clobbered: (%v, %v)", ns, g, ok)
		}
		exp, ok := exposedEntry(t, ns+".ping")
		if !ok || exp.(func(any, []any) any)(nil, nil) != "pong" {
			t.Fatalf("expected __FW_EXPOSED__[%q] registered", ns+".ping")
		}
	})
}

func mustMockMap(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, ok := interop.JSGlobal(name)
	if !ok {
		t.Fatalf("mock global %q missing", name)
	}
	m, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("mock global %q has type %T, want map[string]any", name, raw)
	}
	return m
}
