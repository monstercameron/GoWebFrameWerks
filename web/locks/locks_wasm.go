//go:build js && wasm

package locks

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func navigatorLocks() (lm js.Value, ok bool) {
	defer func() {
		if recover() != nil {
			lm = js.Undefined()
			ok = false
		}
	}()
	navRaw, err := interop.SafeGet(nil, "navigator")
	if err != nil {
		return js.Undefined(), false
	}
	nav, isJS := navRaw.(js.Value)
	if !isJS || nav.IsUndefined() || nav.IsNull() {
		return js.Undefined(), false
	}
	locksRaw, err := interop.SafeGet(nav, "locks")
	if err != nil {
		return js.Undefined(), false
	}
	lm, isJS = locksRaw.(js.Value)
	if !isJS || lm.IsUndefined() || lm.IsNull() {
		return js.Undefined(), false
	}
	reqRaw, err := interop.SafeGet(lm, "request")
	if err != nil {
		return js.Undefined(), false
	}
	reqFn, isJS := reqRaw.(js.Value)
	if !isJS || reqFn.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	return lm, true
}

func supportedPlatform() bool {
	_, ok := navigatorLocks()
	return ok
}

func isSecurityOrUnavailableError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "SecurityError") ||
		strings.Contains(msg, "NotSupportedError")
}

func jsErrorMessage(v js.Value, fallback string) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New(fallback)
	}
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		var nameStr, msgStr string
		if nRaw, err := interop.SafeGet(v, "name"); err == nil {
			if nv, ok := nRaw.(js.Value); ok && nv.Type() == js.TypeString {
				nameStr = nv.String()
			}
		}
		if mRaw, err := interop.SafeGet(v, "message"); err == nil {
			if mv, ok := mRaw.(js.Value); ok && mv.Type() == js.TypeString {
				msgStr = mv.String()
			}
		}
		if nameStr != "" && msgStr != "" {
			return errors.New("locks: " + nameStr + ": " + msgStr)
		}
		if nameStr != "" {
			return errors.New("locks: " + nameStr)
		}
		if msgStr != "" {
			return errors.New("locks: " + msgStr)
		}
	}
	return errors.New("locks: " + v.String())
}

func recoverJSError(r any, fallback string) error {
	switch v := r.(type) {
	case js.Error:
		return jsErrorMessage(v.Value, fallback)
	case error:
		return v
	case string:
		return errors.New("locks: " + v)
	default:
		return errors.New(fallback)
	}
}

func requestPlatform(ctx context.Context, name string, opts Options, fn func(context.Context) error) error {
	if mgr := managerFromContext(ctx); mgr != nil {
		return mgr.Request(ctx, name, opts, fn)
	}

	lm, ok := navigatorLocks()
	if !ok {
		return defaultManager.Request(ctx, name, opts, fn)
	}

	devhook.AssertNotInEventDispatch(ctx, "locks.Request")
	if jsutil.InEventDispatch(ctx) {
		return jsutil.ErrBlockingInEventHandler
	}

	objCtorRaw, err := interop.SafeGet(nil, "Object")
	if err != nil {
		return defaultManager.Request(ctx, name, opts, fn)
	}
	objCtor, ok := objCtorRaw.(js.Value)
	if !ok || objCtor.Type() != js.TypeFunction {
		return defaultManager.Request(ctx, name, opts, fn)
	}

	var jsOpts js.Value
	var abortCtrl js.Value
	hasAbortCtrl := false
	buildErr := func() (bErr error) {
		defer func() {
			if r := recover(); r != nil {
				bErr = recoverJSError(r, "locks: failed to construct options")
			}
		}()
		jsOpts = objCtor.New()
		jsOpts.Set("mode", string(opts.Mode))
		if opts.IfAvailable {
			jsOpts.Set("ifAvailable", true)
		}
		if opts.Steal {
			jsOpts.Set("steal", true)
		}
		// Web Locks API forbids combining signal with ifAvailable or steal.
		if !opts.IfAvailable && !opts.Steal && ctx.Done() != nil {
			if acRaw, acErr := interop.SafeGet(nil, "AbortController"); acErr == nil {
				if acCtor, ok := acRaw.(js.Value); ok && acCtor.Type() == js.TypeFunction {
					ac := acCtor.New()
					if sigRaw, sErr := interop.SafeGet(ac, "signal"); sErr == nil {
						if sig, ok := sigRaw.(js.Value); ok && !sig.IsUndefined() && !sig.IsNull() {
							jsOpts.Set("signal", sig)
							abortCtrl = ac
							hasAbortCtrl = true
						}
					}
				}
			}
		}
		return nil
	}()
	if buildErr != nil {
		return defaultManager.Request(ctx, name, opts, fn)
	}

	lockCtx, cancelLock := context.WithCancel(ctx)
	defer cancelLock()

	var (
		aborted     atomic.Bool
		fnStarted   atomic.Bool
		unavailable atomic.Bool
		fnErr       error
		fnPanic     any
		hasFnPanic  bool
	)

	fnDone := make(chan struct{})
	var fnDoneOnce sync.Once
	closeFnDone := func() { fnDoneOnce.Do(func() { close(fnDone) }) }

	lockCb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].IsUndefined() || args[0].IsNull() {
			unavailable.Store(true)
			closeFnDone()
			return js.Undefined()
		}
		if aborted.Load() {
			closeFnDone()
			return js.Undefined()
		}
		fnStarted.Store(true)

		promiseRaw, pErr := interop.SafeGet(nil, "Promise")
		promiseCtor, isFn := promiseRaw.(js.Value)
		if pErr != nil || !isFn || promiseCtor.Type() != js.TypeFunction {
			go func() {
				defer closeFnDone()
				defer func() {
					if r := recover(); r != nil {
						fnPanic = r
						hasFnPanic = true
					}
				}()
				fnErr = fn(lockCtx)
			}()
			return js.Undefined()
		}

		var resolveFn js.Value
		execFn := js.FuncOf(func(_ js.Value, pArgs []js.Value) any {
			if len(pArgs) > 0 {
				resolveFn = pArgs[0]
			}
			return nil
		})
		var holdPromise js.Value
		func() {
			defer execFn.Release()
			defer func() { _ = recover() }()
			holdPromise = promiseCtor.New(execFn)
		}()

		go func() {
			defer closeFnDone()
			defer func() {
				if !resolveFn.IsUndefined() && !resolveFn.IsNull() {
					defer func() { _ = recover() }()
					resolveFn.Invoke()
				}
			}()
			defer func() {
				if r := recover(); r != nil {
					fnPanic = r
					hasFnPanic = true
				}
			}()
			fnErr = fn(lockCtx)
		}()

		return holdPromise
	})

	if hasAbortCtrl {
		stopAbort := context.AfterFunc(ctx, func() {
			if !fnStarted.Load() {
				aborted.Store(true)
				defer func() { _ = recover() }()
				abortCtrl.Call("abort")
			}
		})
		defer stopAbort()
	}

	var reqPromise js.Value
	callErr := func() (cErr error) {
		defer func() {
			if r := recover(); r != nil {
				cErr = recoverJSError(r, "locks: navigator.locks.request threw")
			}
		}()
		reqPromise = lm.Call("request", name, jsOpts, lockCb)
		return nil
	}()
	if callErr != nil {
		lockCb.Release()
		if isSecurityOrUnavailableError(callErr) {
			return defaultManager.Request(ctx, name, opts, fn)
		}
		return callErr
	}

	settledCh := make(chan error, 1)
	var thenFn, catchFn js.Func
	thenFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
		settledCh <- nil
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		settledCh <- jsErrorMessage(reason, "locks: request rejected")
		return nil
	})

	thenErr := func() (tErr error) {
		defer func() {
			if r := recover(); r != nil {
				tErr = recoverJSError(r, "locks: promise.then failed")
			}
		}()
		reqPromise.Call("then", thenFn, catchFn)
		return nil
	}()
	if thenErr != nil {
		lockCb.Release()
		thenFn.Release()
		catchFn.Release()
		if isSecurityOrUnavailableError(thenErr) {
			return defaultManager.Request(ctx, name, opts, fn)
		}
		return thenErr
	}

	var reqErr error
	select {
	case reqErr = <-settledCh:
		lockCb.Release()
		thenFn.Release()
		catchFn.Release()
	case <-ctx.Done():
		aborted.Store(true)
		if hasAbortCtrl && !fnStarted.Load() {
			func() {
				defer func() { _ = recover() }()
				abortCtrl.Call("abort")
			}()
		}
		if fnStarted.Load() {
			reqErr = <-settledCh
			lockCb.Release()
			thenFn.Release()
			catchFn.Release()
		} else {
			go func() {
				<-settledCh
				lockCb.Release()
				thenFn.Release()
				catchFn.Release()
			}()
			return ctx.Err()
		}
	}

	if fnStarted.Load() {
		<-fnDone
	}
	if hasFnPanic {
		panic(fnPanic)
	}
	if unavailable.Load() {
		return ErrLockUnavailable
	}
	if fnStarted.Load() {
		return fnErr
	}
	if reqErr != nil {
		if isSecurityOrUnavailableError(reqErr) {
			return defaultManager.Request(ctx, name, opts, fn)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return reqErr
	}
	return nil
}

func queryPlatform(ctx context.Context) (Snapshot, error) {
	if mgr := managerFromContext(ctx); mgr != nil {
		return mgr.Query(ctx)
	}

	lm, ok := navigatorLocks()
	if !ok {
		return defaultManager.Query(ctx)
	}

	qFnRaw, err := interop.SafeGet(lm, "query")
	if err != nil {
		return defaultManager.Query(ctx)
	}
	qFn, isJS := qFnRaw.(js.Value)
	if !isJS || qFn.Type() != js.TypeFunction {
		return defaultManager.Query(ctx)
	}

	devhook.AssertNotInEventDispatch(ctx, "locks.Query")
	if jsutil.InEventDispatch(ctx) {
		return Snapshot{}, jsutil.ErrBlockingInEventHandler
	}

	var qPromise js.Value
	callErr := func() (cErr error) {
		defer func() {
			if r := recover(); r != nil {
				cErr = recoverJSError(r, "locks: navigator.locks.query threw")
			}
		}()
		qPromise = lm.Call("query")
		return nil
	}()
	if callErr != nil {
		if isSecurityOrUnavailableError(callErr) {
			return defaultManager.Query(ctx)
		}
		return Snapshot{}, callErr
	}

	resVal, err := awaitLocksPromise(ctx, qPromise)
	if err != nil {
		if isSecurityOrUnavailableError(err) {
			return defaultManager.Query(ctx)
		}
		return Snapshot{}, err
	}

	return parseSnapshotJS(resVal), nil
}

type locksPromiseResult struct {
	val js.Value
	err error
}

func awaitLocksPromise(ctx context.Context, p js.Value) (js.Value, error) {
	devhook.AssertNotInEventDispatch(ctx, "locks.awaitLocksPromise")
	if jsutil.InEventDispatch(ctx) {
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	ch := make(chan locksPromiseResult, 1)
	var thenFn, catchFn js.Func
	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		ch <- locksPromiseResult{val: v}
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		ch <- locksPromiseResult{err: jsErrorMessage(reason, "locks: query rejected")}
		return nil
	})

	callErr := func() (cErr error) {
		defer func() {
			if r := recover(); r != nil {
				cErr = recoverJSError(r, "locks: query promise.then failed")
			}
		}()
		p.Call("then", thenFn, catchFn)
		return nil
	}()
	if callErr != nil {
		thenFn.Release()
		catchFn.Release()
		return js.Undefined(), callErr
	}

	select {
	case res := <-ch:
		thenFn.Release()
		catchFn.Release()
		return res.val, res.err
	case <-ctx.Done():
		go func() {
			<-ch
			thenFn.Release()
			catchFn.Release()
		}()
		return js.Undefined(), ctx.Err()
	}
}

func parseSnapshotJS(v js.Value) Snapshot {
	var snap Snapshot
	if v.IsUndefined() || v.IsNull() {
		return snap
	}
	if heldRaw, err := interop.SafeGet(v, "held"); err == nil {
		if hv, ok := heldRaw.(js.Value); ok {
			snap.Held = parseLockListJS(hv)
		}
	}
	if pendRaw, err := interop.SafeGet(v, "pending"); err == nil {
		if pv, ok := pendRaw.(js.Value); ok {
			snap.Pending = parseLockListJS(pv)
		}
	}
	return snap
}

func parseLockListJS(arr js.Value) []LockInfo {
	if arr.IsUndefined() || arr.IsNull() {
		return nil
	}
	lenRaw, err := interop.SafeGet(arr, "length")
	if err != nil {
		return nil
	}
	lenVal, ok := lenRaw.(js.Value)
	if !ok || lenVal.Type() != js.TypeNumber || lenVal.Int() <= 0 {
		return nil
	}
	n := lenVal.Int()
	out := make([]LockInfo, 0, n)
	for i := 0; i < n; i++ {
		var item js.Value
		func() {
			defer func() { _ = recover() }()
			item = arr.Index(i)
		}()
		if item.IsUndefined() || item.IsNull() {
			continue
		}
		var info LockInfo
		if raw, err := interop.SafeGet(item, "name"); err == nil {
			if sv, ok := raw.(js.Value); ok && sv.Type() == js.TypeString {
				info.Name = sv.String()
			}
		}
		if raw, err := interop.SafeGet(item, "mode"); err == nil {
			if sv, ok := raw.(js.Value); ok && sv.Type() == js.TypeString {
				info.Mode = Mode(sv.String())
			}
		}
		if raw, err := interop.SafeGet(item, "clientId"); err == nil {
			if sv, ok := raw.(js.Value); ok && sv.Type() == js.TypeString {
				info.ClientID = sv.String()
			}
		}
		out = append(out, info)
	}
	return out
}
