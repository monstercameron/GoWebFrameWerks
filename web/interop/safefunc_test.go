//go:build !js || !wasm

package interop_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func TestPanicErrorFormattingAndUnwrap(t *testing.T) {
	var nilErr *interop.PanicError
	if nilErr.Error() != "" {
		t.Fatalf("nil PanicError.Error() = %q, want empty", nilErr.Error())
	}
	if nilErr.Unwrap() != nil {
		t.Fatalf("nil PanicError.Unwrap() = %v, want nil", nilErr.Unwrap())
	}

	sentinel := errors.New("boom-sentinel")
	peErr := &interop.PanicError{Value: sentinel, Stack: []byte("stack")}
	if !strings.Contains(peErr.Error(), string(errcode.ConcPanic)) || !strings.Contains(peErr.Error(), "boom-sentinel") {
		t.Fatalf("PanicError(error).Error() = %q", peErr.Error())
	}
	if !errors.Is(peErr, sentinel) {
		t.Fatalf("errors.Is(peErr, sentinel) = false, want true")
	}

	peStr := &interop.PanicError{Value: "string-boom"}
	if !strings.Contains(peStr.Error(), string(errcode.ConcPanic)) || !strings.Contains(peStr.Error(), "string-boom") {
		t.Fatalf("PanicError(string).Error() = %q", peStr.Error())
	}
	if peStr.Unwrap() != nil {
		t.Fatalf("PanicError(string).Unwrap() = %v, want nil", peStr.Unwrap())
	}

	peInt := &interop.PanicError{Value: 12345}
	if peInt.Error() != "["+string(errcode.ConcPanic)+"] panic recovered" {
		t.Fatalf("PanicError(int).Error() = %q", peInt.Error())
	}
	if peInt.Unwrap() != nil {
		t.Fatalf("PanicError(int).Unwrap() = %v, want nil", peInt.Unwrap())
	}
}

func TestSafeFuncNormalReturnAndEventDispatchGuard(t *testing.T) {
	ctx, owner := rx.NewRootContext(jsutil.WithDispatchScope(context.Background()))
	defer owner.Dispose()

	var sawInDispatch bool
	jsVal, release := interop.SafeFunc(ctx, func(this any, args []any) any {
		sawInDispatch = jsutil.InEventDispatch(ctx)
		prefix, _ := this.(string)
		if len(args) == 0 {
			return prefix
		}
		suffix, _ := args[0].(string)
		return prefix + ":" + suffix
	})
	defer release()

	cb, ok := jsVal.(func(any, []any) any)
	if !ok || cb == nil {
		t.Fatalf("SafeFunc returned %T, want func(any, []any) any", jsVal)
	}

	if jsutil.InEventDispatch(ctx) {
		t.Fatal("expected InEventDispatch() == false before callback")
	}
	got := cb("widget", []any{"ready"})
	if got != "widget:ready" {
		t.Fatalf("callback returned %v, want %q", got, "widget:ready")
	}
	if !sawInDispatch {
		t.Fatal("expected jsutil.InEventDispatch() == true inside SafeFunc callback")
	}
	if jsutil.InEventDispatch(ctx) {
		t.Fatal("expected jsutil.InEventDispatch() == false after callback")
	}
}

func TestSafeFuncPanicRecoveryAndOwnerEscalation(t *testing.T) {
	rootCtx, rootOwner := rx.NewRootContext(jsutil.WithDispatchScope(context.Background()))
	defer rootOwner.Dispose()

	childOwner := rootOwner.NewChild()
	childCtx := rx.WithOwner(rootCtx, childOwner)

	var reported []error
	rootOwner.SetErrorHandler(func(err error) bool {
		reported = append(reported, err)
		return true
	})

	sentinel := errors.New("callback-failure")

	cbStrVal, relStr := interop.SafeFunc(childCtx, func(_ any, _ []any) any {
		panic("kaboom-string")
	})
	defer relStr()
	cbStr := cbStrVal.(func(any, []any) any)

	cbErrVal, relErr := interop.SafeFunc(childCtx, func(_ any, _ []any) any {
		panic(sentinel)
	})
	defer relErr()
	cbErr := cbErrVal.(func(any, []any) any)

	if ret := cbStr(nil, nil); ret != nil {
		t.Fatalf("panicking SafeFunc returned %v, want nil", ret)
	}
	if jsutil.InEventDispatch(childCtx) {
		t.Fatal("InEventDispatch must be reset even after panic")
	}
	if ret := cbErr(nil, nil); ret != nil {
		t.Fatalf("panicking SafeFunc(error) returned %v, want nil", ret)
	}

	if len(reported) != 2 {
		t.Fatalf("expected 2 escalated errors, got %d", len(reported))
	}

	var pe1 *interop.PanicError
	if !errors.As(reported[0], &pe1) || pe1 == nil {
		t.Fatalf("first reported error is %T, want *interop.PanicError", reported[0])
	}
	if pe1.Value != "kaboom-string" {
		t.Fatalf("pe1.Value = %v, want %q", pe1.Value, "kaboom-string")
	}
	if len(pe1.Stack) == 0 {
		t.Fatal("expected non-empty stack trace in PanicError")
	}
	if !strings.Contains(pe1.Error(), string(errcode.ConcPanic)) {
		t.Fatalf("pe1.Error() missing ConcPanic code: %q", pe1.Error())
	}

	var pe2 *interop.PanicError
	if !errors.As(reported[1], &pe2) || pe2 == nil {
		t.Fatalf("second reported error is %T, want *interop.PanicError", reported[1])
	}
	if !errors.Is(pe2, sentinel) {
		t.Fatalf("expected pe2 to unwrap to sentinel error, got %v", pe2.Unwrap())
	}
}

func TestSafeFuncReleaseIdempotencyOwnerCleanupAndContextCancel(t *testing.T) {
	t.Run("explicit_release_idempotent", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		var calls atomic.Int32
		jsVal, release := interop.SafeFunc(ctx, func(_ any, _ []any) any {
			return int(calls.Add(1))
		})
		cb := jsVal.(func(any, []any) any)

		if got := cb(nil, nil); got != 1 {
			t.Fatalf("first call = %v, want 1", got)
		}
		release()
		release() // must be idempotent
		release()

		if got := cb(nil, nil); got != nil {
			t.Fatalf("call after release = %v, want nil", got)
		}
		if calls.Load() != 1 {
			t.Fatalf("expected fn not called after release, calls=%d", calls.Load())
		}
	})

	t.Run("owner_dispose_releases", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())

		var calls atomic.Int32
		jsVal, release := interop.SafeFunc(ctx, func(_ any, _ []any) any {
			return int(calls.Add(1))
		})
		cb := jsVal.(func(any, []any) any)

		if got := cb(nil, nil); got != 1 {
			t.Fatalf("before dispose = %v, want 1", got)
		}
		owner.Dispose()

		if got := cb(nil, nil); got != nil {
			t.Fatalf("after owner.Dispose() = %v, want nil", got)
		}
		// Calling release after owner disposal must remain a safe no-op.
		release()
		if calls.Load() != 1 {
			t.Fatalf("expected calls == 1 after dispose, got %d", calls.Load())
		}
	})

	t.Run("context_cancel_releases", func(t *testing.T) {
		baseCtx, cancel := context.WithCancel(context.Background())
		ctx, owner := rx.NewRootContext(baseCtx)
		defer owner.Dispose()

		var calls atomic.Int32
		jsVal, release := interop.SafeFunc(ctx, func(_ any, _ []any) any {
			return int(calls.Add(1))
		})
		defer release()
		cb := jsVal.(func(any, []any) any)

		if got := cb(nil, nil); got != 1 {
			t.Fatalf("before cancel = %v, want 1", got)
		}
		cancel()

		if got := cb(nil, nil); got != nil {
			t.Fatalf("after cancel = %v, want nil", got)
		}
		if calls.Load() != 1 {
			t.Fatalf("expected calls == 1 after cancel, got %d", calls.Load())
		}
	})

	t.Run("already_closed_or_nil_fn_returns_noop", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		var called atomic.Bool
		jsVal, rel := interop.SafeFunc(canceledCtx, func(_ any, _ []any) any {
			called.Store(true)
			return "bad"
		})
		cb := jsVal.(func(any, []any) any)
		if got := cb(nil, nil); got != nil {
			t.Fatalf("canceled ctx SafeFunc returned %v, want nil", got)
		}
		rel()
		if called.Load() {
			t.Fatal("fn must not execute for already-canceled context")
		}

		disposedCtx, disposedOwner := rx.NewRootContext(context.Background())
		disposedOwner.Dispose()
		jsVal2, rel2 := interop.SafeFunc(disposedCtx, func(_ any, _ []any) any {
			called.Store(true)
			return "bad"
		})
		cb2 := jsVal2.(func(any, []any) any)
		if got := cb2(nil, nil); got != nil {
			t.Fatalf("disposed owner SafeFunc returned %v, want nil", got)
		}
		rel2()
		if called.Load() {
			t.Fatal("fn must not execute for already-disposed owner")
		}

		jsVal3, rel3 := interop.SafeFunc(context.Background(), nil)
		cb3 := jsVal3.(func(any, []any) any)
		if got := cb3(nil, nil); got != nil {
			t.Fatalf("nil fn SafeFunc returned %v, want nil", got)
		}
		rel3()
	})
}

func TestExposeFuncLifecyclePanicAndIsolation(t *testing.T) {
	t.Run("empty_name_is_noop", func(t *testing.T) {
		rel := interop.ExposeFunc(context.Background(), "", func(_ []any) any { return 1 })
		rel()
		if _, ok := interop.JSGlobal(""); ok {
			t.Fatal("empty name must not be registered")
		}
	})

	t.Run("expose_invoke_panic_and_manual_release", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		var caught error
		owner.SetErrorHandler(func(err error) bool {
			caught = err
			return true
		})

		const name = "__fw_test_expose_manual__"
		release := interop.ExposeFunc(ctx, name, func(args []any) any {
			if len(args) > 0 && args[0] == "boom" {
				panic("exposed-panic")
			}
			return "ok"
		})

		raw, ok := interop.JSGlobal(name)
		if !ok {
			t.Fatalf("JSGlobal(%q) not found after ExposeFunc", name)
		}
		cb, ok := raw.(func(any, []any) any)
		if !ok {
			t.Fatalf("JSGlobal(%q) returned %T, want func(any, []any) any", name, raw)
		}

		if got := cb(nil, []any{"ping"}); got != "ok" {
			t.Fatalf("exposed cb returned %v, want ok", got)
		}
		if got := cb(nil, []any{"boom"}); got != nil {
			t.Fatalf("panicking exposed cb returned %v, want nil", got)
		}
		var pe *interop.PanicError
		if !errors.As(caught, &pe) || pe == nil || pe.Value != "exposed-panic" {
			t.Fatalf("expected escalated PanicError('exposed-panic'), got %v", caught)
		}

		release()
		release() // idempotent

		if _, exists := interop.JSGlobal(name); exists {
			t.Fatalf("JSGlobal(%q) still present after release()", name)
		}
		if got := cb(nil, []any{"ping"}); got != nil {
			t.Fatalf("retained exposed cb after release returned %v, want nil", got)
		}
	})

	t.Run("owner_dispose_deletes_global", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		const name = "__fw_test_expose_owner__"
		_ = interop.ExposeFunc(ctx, name, func(_ []any) any { return 42 })

		if _, ok := interop.JSGlobal(name); !ok {
			t.Fatalf("JSGlobal(%q) missing before dispose", name)
		}
		owner.Dispose()
		if _, ok := interop.JSGlobal(name); ok {
			t.Fatalf("JSGlobal(%q) still present after owner.Dispose()", name)
		}
	})

	t.Run("context_cancel_deletes_global", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			const name = "__fw_test_expose_cancel__"
			_ = interop.ExposeFunc(ctx, name, func(_ []any) any { return 7 })

			if _, ok := interop.JSGlobal(name); !ok {
				t.Fatalf("JSGlobal(%q) missing before cancel", name)
			}
			cancel()

			deadline := time.Now().Add(500 * time.Millisecond)
			for time.Now().Before(deadline) {
				if _, ok := interop.JSGlobal(name); !ok {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			t.Fatalf("JSGlobal(%q) still present after ctx cancel", name)
		})
	})

	t.Run("reexpose_same_name_does_not_clobber_newer", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		const name = "__fw_test_expose_overwrite__"
		rel1 := interop.ExposeFunc(ctx, name, func(_ []any) any { return "first" })
		rel2 := interop.ExposeFunc(ctx, name, func(_ []any) any { return "second" })

		// Releasing the superseded registration must not delete the active one.
		rel1()
		raw, ok := interop.JSGlobal(name)
		if !ok {
			t.Fatalf("JSGlobal(%q) was clobbered by old release()", name)
		}
		if got := raw.(func(any, []any) any)(nil, nil); got != "second" {
			t.Fatalf("active callback returned %v, want second", got)
		}

		rel2()
		if _, ok := interop.JSGlobal(name); ok {
			t.Fatalf("JSGlobal(%q) still present after second release()", name)
		}
	})
}
