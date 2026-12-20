//go:build js && wasm

package scheduler

import (
	"context"
	"errors"
	"math"
	"runtime"
	"sync"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func yieldPlatform(ctx context.Context) error {
	devhook.AssertNotInEventDispatch(ctx, "scheduler.Yield")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if ok, err := waitSchedulerYield(ctx); ok {
		return err
	}
	if ok, err := waitSchedulerPostTask(ctx, PriorityUserVisible); ok {
		return err
	}
	return waitTimeout(ctx, 0)
}

func postTaskPlatform(ctx context.Context, priority Priority, fn func()) error {
	devhook.AssertNotInEventDispatch(ctx, "scheduler.PostTask")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if ok, err := waitSchedulerPostTask(ctx, priority); ok {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		fn()
		return nil
	}

	if priority == PriorityBackground {
		if _, err := requestIdlePlatform(ctx, 0); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		fn()
		return nil
	}

	if err := waitTimeout(ctx, 0); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	fn()
	return nil
}

func requestIdlePlatform(ctx context.Context, timeout time.Duration) (IdleDeadline, error) {
	devhook.AssertNotInEventDispatch(ctx, "scheduler.RequestIdle")
	if jsutil.InEventDispatch(ctx) {
		return IdleDeadline{}, jsutil.ErrBlockingInEventHandler
	}
	if err := ctx.Err(); err != nil {
		return IdleDeadline{}, err
	}

	ricFn, hasRIC := safeWindowFunc("requestIdleCallback")
	if hasRIC {
		d, ok, err := waitRequestIdleCallback(ctx, ricFn, timeout)
		if ok {
			return d, err
		}
	}

	// Fallback for Safari and hosts without requestIdleCallback.
	start := time.Now()
	if err := waitTimeout(ctx, 1); err != nil {
		return IdleDeadline{}, err
	}
	didTimeout := timeout > 0 && time.Since(start) >= timeout
	return IdleDeadline{
		TimeRemainingMs: 16,
		DidTimeout:      didTimeout,
	}, nil
}

func waitSchedulerYield(ctx context.Context) (bool, error) {
	sched, ok := safeGlobal("scheduler")
	if !ok || !hasFunc(sched, "yield") {
		return false, nil
	}
	p, ok := safeCall(sched, "yield")
	if !ok || !hasFunc(p, "then") {
		return false, nil
	}
	return true, awaitPromise(ctx, p, nil, nil)
}

func waitSchedulerPostTask(ctx context.Context, priority Priority) (bool, error) {
	sched, ok := safeGlobal("scheduler")
	if !ok || !hasFunc(sched, "postTask") {
		return false, nil
	}
	opts, ok := safeNewObject()
	if !ok {
		return false, nil
	}
	if !safeSetProp(opts, "priority", string(priority)) {
		return false, nil
	}

	var abortCtrl js.Value
	var hasAbort bool
	if acCtor, ok := safeGlobal("AbortController"); ok {
		if ac, ok := safeNew(acCtor); ok {
			if sig, ok := safeProp(ac, "signal"); ok {
				if safeSetProp(opts, "signal", sig) {
					abortCtrl = ac
					hasAbort = true
				}
			}
		}
	}

	taskCB := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		return nil
	})

	p, ok := safeCall(sched, "postTask", taskCB, opts)
	if !ok || !hasFunc(p, "then") {
		taskCB.Release()
		return false, nil
	}

	var onCancel func()
	if hasAbort {
		onCancel = func() {
			safeCall(abortCtrl, "abort")
		}
	}

	return true, awaitPromise(ctx, p, onCancel, func() {
		taskCB.Release()
	})
}

func awaitPromise(ctx context.Context, p js.Value, onCancel func(), onSettled func()) error {
	devhook.AssertNotInEventDispatch(ctx, "scheduler.awaitPromise")
	if jsutil.InEventDispatch(ctx) {
		if onSettled != nil {
			onSettled()
		}
		return jsutil.ErrBlockingInEventHandler
	}
	ch := make(chan error, 1)
	var thenFn, catchFn js.Func
	var relOnce sync.Once
	release := func() {
		relOnce.Do(func() {
			thenFn.Release()
			catchFn.Release()
			if onSettled != nil {
				onSettled()
			}
		})
	}

	thenFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		select {
		case ch <- nil:
		default:
		}
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var err error
		if len(args) > 0 {
			err = jsReasonToError(args[0])
		} else {
			err = errors.New("scheduler: promise rejected")
		}
		select {
		case ch <- err:
		default:
		}
		return nil
	})

	if _, ok := safeCall(p, "then", thenFn, catchFn); !ok {
		release()
		return errors.New("scheduler: failed to attach promise handler")
	}

	select {
	case err := <-ch:
		release()
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		return err
	case <-ctx.Done():
		if onCancel != nil {
			onCancel()
		}
		go func() {
			<-ch
			release()
		}()
		return ctx.Err()
	}
}

func waitRequestIdleCallback(ctx context.Context, ricFn js.Value, timeout time.Duration) (IdleDeadline, bool, error) {
	devhook.AssertNotInEventDispatch(ctx, "scheduler.RequestIdle")
	if jsutil.InEventDispatch(ctx) {
		return IdleDeadline{}, true, jsutil.ErrBlockingInEventHandler
	}
	ch := make(chan IdleDeadline, 1)
	var mu sync.Mutex
	var fired bool
	var released bool

	var cb js.Func
	cb = js.FuncOf(func(_ js.Value, args []js.Value) any {
		mu.Lock()
		if released {
			mu.Unlock()
			return nil
		}
		fired = true
		mu.Unlock()

		var d IdleDeadline
		if len(args) > 0 && !args[0].IsUndefined() && !args[0].IsNull() {
			if remVal, ok := safeCall(args[0], "timeRemaining"); ok && remVal.Type() == js.TypeNumber {
				if rem := remVal.Float(); !math.IsNaN(rem) && rem >= 0 {
					d.TimeRemainingMs = rem
				}
			}
			if dt, ok := safeBool(args[0], "didTimeout"); ok {
				d.DidTimeout = dt
			}
		}
		select {
		case ch <- d:
		default:
		}
		return nil
	})

	var handle js.Value
	var ok bool
	if timeout > 0 {
		if opts, optsOK := safeNewObject(); optsOK {
			ms := timeout.Milliseconds()
			if ms <= 0 {
				ms = 1
			}
			if safeSetProp(opts, "timeout", int(ms)) {
				handle, ok = safeInvoke(ricFn, cb, opts)
			}
		}
	}
	if !ok {
		handle, ok = safeInvoke(ricFn, cb)
	}
	if !ok {
		mu.Lock()
		released = true
		cb.Release()
		mu.Unlock()
		return IdleDeadline{}, false, nil
	}

	select {
	case d := <-ch:
		mu.Lock()
		if !released {
			released = true
			cb.Release()
		}
		mu.Unlock()
		if err := ctx.Err(); err != nil {
			return IdleDeadline{}, true, err
		}
		return d, true, nil
	case <-ctx.Done():
		cancelled := false
		if cancelFn, hasCancel := safeWindowFunc("cancelIdleCallback"); hasCancel {
			_, cancelled = safeInvoke(cancelFn, handle)
		}
		mu.Lock()
		if fired || cancelled {
			if !released {
				released = true
				cb.Release()
			}
			mu.Unlock()
		} else {
			mu.Unlock()
			go func() {
				<-ch
				mu.Lock()
				if !released {
					released = true
					cb.Release()
				}
				mu.Unlock()
			}()
		}
		return IdleDeadline{}, true, ctx.Err()
	}
}

func waitTimeout(ctx context.Context, delayMs int) error {
	devhook.AssertNotInEventDispatch(ctx, "scheduler.waitTimeout")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	stFn, ok := safeWindowFunc("setTimeout")
	if !ok {
		runtime.Gosched()
		return ctx.Err()
	}

	ch := make(chan struct{}, 1)
	var mu sync.Mutex
	var fired bool
	var released bool

	var cb js.Func
	cb = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		mu.Lock()
		if released {
			mu.Unlock()
			return nil
		}
		fired = true
		mu.Unlock()

		select {
		case ch <- struct{}{}:
		default:
		}
		return nil
	})

	handle, ok := safeInvoke(stFn, cb, delayMs)
	if !ok {
		mu.Lock()
		released = true
		cb.Release()
		mu.Unlock()
		runtime.Gosched()
		return ctx.Err()
	}

	select {
	case <-ch:
		mu.Lock()
		if !released {
			released = true
			cb.Release()
		}
		mu.Unlock()
		return ctx.Err()
	case <-ctx.Done():
		cancelled := false
		if ctFn, hasClear := safeWindowFunc("clearTimeout"); hasClear {
			_, cancelled = safeInvoke(ctFn, handle)
		}
		mu.Lock()
		if fired || cancelled {
			if !released {
				released = true
				cb.Release()
			}
			mu.Unlock()
		} else {
			mu.Unlock()
			go func() {
				<-ch
				mu.Lock()
				if !released {
					released = true
					cb.Release()
				}
				mu.Unlock()
			}()
		}
		return ctx.Err()
	}
}

func jsReasonToError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("scheduler: task rejected")
	}
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		if msg, ok := safeString(v, "message"); ok && msg != "" {
			return errors.New("scheduler: " + msg)
		}
		if name, ok := safeString(v, "name"); ok && name != "" {
			return errors.New("scheduler: " + name)
		}
	}
	if v.Type() == js.TypeString {
		return errors.New("scheduler: " + v.String())
	}
	return errors.New("scheduler: task rejected")
}

func safeGlobal(prop string) (val js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	raw, err := interop.SafeGet(nil, prop)
	if err != nil {
		return js.Undefined(), false
	}
	v, ok := raw.(js.Value)
	if !ok || v.IsUndefined() || v.IsNull() {
		return js.Undefined(), false
	}
	return v, true
}

func safeWindowFunc(prop string) (js.Value, bool) {
	if win, ok := safeGlobal("window"); ok {
		if fn, ok := safeProp(win, prop); ok && fn.Type() == js.TypeFunction {
			return fn, true
		}
	}
	if fn, ok := safeGlobal(prop); ok && fn.Type() == js.TypeFunction {
		return fn, true
	}
	return js.Undefined(), false
}

func safeProp(target js.Value, prop string) (val js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	if target.IsUndefined() || target.IsNull() {
		return js.Undefined(), false
	}
	raw, err := interop.SafeGet(target, prop)
	if err != nil {
		return js.Undefined(), false
	}
	v, ok := raw.(js.Value)
	if !ok || v.IsUndefined() || v.IsNull() {
		return js.Undefined(), false
	}
	return v, true
}

func hasFunc(target js.Value, prop string) bool {
	fn, ok := safeProp(target, prop)
	return ok && fn.Type() == js.TypeFunction
}

func safeCall(target js.Value, method string, args ...any) (val js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	if !hasFunc(target, method) {
		return js.Undefined(), false
	}
	return target.Call(method, args...), true
}

func safeInvoke(fn js.Value, args ...any) (val js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	if fn.IsUndefined() || fn.IsNull() || fn.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	return fn.Invoke(args...), true
}

func safeNew(ctor js.Value, args ...any) (val js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			val = js.Undefined()
			ok = false
		}
	}()
	if ctor.IsUndefined() || ctor.IsNull() || ctor.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	return ctor.New(args...), true
}

func safeNewObject() (js.Value, bool) {
	ctor, ok := safeGlobal("Object")
	if !ok {
		return js.Undefined(), false
	}
	return safeNew(ctor)
}

func safeSetProp(target js.Value, prop string, value any) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return interop.SafeSet(target, prop, value) == nil
}

func safeString(target js.Value, prop string) (string, bool) {
	v, ok := safeProp(target, prop)
	if !ok || v.Type() != js.TypeString {
		return "", false
	}
	return v.String(), true
}

func safeBool(target js.Value, prop string) (bool, bool) {
	v, ok := safeProp(target, prop)
	if !ok || v.Type() != js.TypeBoolean {
		return false, false
	}
	return v.Bool(), true
}
