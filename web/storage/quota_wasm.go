//go:build js && wasm

package storage

import (
	"context"
	"errors"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func classifyQuotaErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "SecurityError") {
		return ErrSecurity
	}
	if strings.Contains(msg, "QuotaExceededError") {
		return ErrQuotaExceeded
	}
	return err
}

func jsStorageManager() (js.Value, bool, error) {
	navRaw, err := interop.SafeGet(nil, "navigator")
	if err != nil {
		return js.Undefined(), false, classifyQuotaErr(err)
	}
	nav, ok := navRaw.(js.Value)
	if !ok || nav.IsUndefined() || nav.IsNull() {
		return js.Undefined(), false, nil
	}
	smRaw, err := interop.SafeGet(nav, "storage")
	if err != nil {
		return js.Undefined(), false, classifyQuotaErr(err)
	}
	sm, ok := smRaw.(js.Value)
	if !ok || sm.IsUndefined() || sm.IsNull() {
		return js.Undefined(), false, nil
	}
	return sm, true, nil
}

func callQuotaMethod(sm js.Value, method string) (p js.Value, supported bool, err error) {
	fnRaw, getErr := interop.SafeGet(sm, method)
	if getErr != nil {
		return js.Undefined(), false, classifyQuotaErr(getErr)
	}
	fn, ok := fnRaw.(js.Value)
	if !ok || fn.Type() != js.TypeFunction {
		return js.Undefined(), false, nil
	}
	defer func() {
		if r := recover(); r != nil {
			supported = true
			switch v := r.(type) {
			case js.Error:
				err = classifyQuotaErr(errors.New("storage: " + v.Error()))
			case error:
				err = classifyQuotaErr(v)
			default:
				err = ErrSecurity
			}
		}
	}()
	return sm.Call(method), true, nil
}

type quotaPromiseResult struct {
	val js.Value
	err error
}

func awaitQuotaPromise(ctx context.Context, p js.Value) (js.Value, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return js.Undefined(), err
	}
	devhook.AssertNotInEventDispatch(ctx, "storage.awaitQuotaPromise")
	if jsutil.InEventDispatch(ctx) {
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	ch := make(chan quotaPromiseResult, 1)
	var thenFn, catchFn js.Func
	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		ch <- quotaPromiseResult{val: v}
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		ch <- quotaPromiseResult{err: quotaPromiseError(reason)}
		return nil
	})
	var callErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				if je, ok := r.(js.Error); ok {
					callErr = classifyQuotaErr(errors.New("storage: " + je.Error()))
				} else {
					callErr = errors.New("storage: promise call failed")
				}
			}
		}()
		p.Call("then", thenFn, catchFn)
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

func quotaPromiseError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("storage: quota request rejected")
	}
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		name := v.Get("name")
		msg := v.Get("message")
		if name.Type() == js.TypeString && name.String() == "SecurityError" {
			return ErrSecurity
		}
		if msg.Type() == js.TypeString && msg.String() != "" {
			return classifyQuotaErr(errors.New("storage: " + msg.String()))
		}
	}
	return classifyQuotaErr(errors.New("storage: " + v.String()))
}

func estimatePlatform(ctx context.Context) (StorageEstimate, error) {
	sm, ok, err := jsStorageManager()
	if err != nil {
		return StorageEstimate{}, err
	}
	if !ok {
		return StorageEstimate{Supported: false}, nil
	}
	devhook.AssertNotInEventDispatch(ctx, "storage.Estimate")
	if jsutil.InEventDispatch(ctx) {
		return StorageEstimate{}, jsutil.ErrBlockingInEventHandler
	}
	p, supported, err := callQuotaMethod(sm, "estimate")
	if err != nil {
		return StorageEstimate{}, err
	}
	if !supported {
		return StorageEstimate{Supported: false}, nil
	}
	res, err := awaitQuotaPromise(ctx, p)
	if err != nil {
		return StorageEstimate{}, err
	}
	var usage, quota int64
	if !res.IsUndefined() && !res.IsNull() {
		if uRaw, uErr := interop.SafeGet(res, "usage"); uErr == nil {
			if uv, ok := uRaw.(js.Value); ok && uv.Type() == js.TypeNumber {
				usage = int64(uv.Float())
			}
		}
		if qRaw, qErr := interop.SafeGet(res, "quota"); qErr == nil {
			if qv, ok := qRaw.(js.Value); ok && qv.Type() == js.TypeNumber {
				quota = int64(qv.Float())
			}
		}
	}
	return StorageEstimate{
		Usage:     usage,
		Quota:     quota,
		Supported: true,
	}, nil
}

func persistPlatform(ctx context.Context) (bool, error) {
	sm, ok, err := jsStorageManager()
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	devhook.AssertNotInEventDispatch(ctx, "storage.Persist")
	if jsutil.InEventDispatch(ctx) {
		return false, jsutil.ErrBlockingInEventHandler
	}
	p, supported, err := callQuotaMethod(sm, "persist")
	if err != nil {
		return false, err
	}
	if !supported {
		return false, nil
	}
	res, err := awaitQuotaPromise(ctx, p)
	if err != nil {
		return false, err
	}
	if res.Type() == js.TypeBoolean {
		return res.Bool(), nil
	}
	return res.Truthy(), nil
}

func persistedPlatform(ctx context.Context) (bool, error) {
	sm, ok, err := jsStorageManager()
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	devhook.AssertNotInEventDispatch(ctx, "storage.Persisted")
	if jsutil.InEventDispatch(ctx) {
		return false, jsutil.ErrBlockingInEventHandler
	}
	p, supported, err := callQuotaMethod(sm, "persisted")
	if err != nil {
		return false, err
	}
	if !supported {
		return false, nil
	}
	res, err := awaitQuotaPromise(ctx, p)
	if err != nil {
		return false, err
	}
	if res.Type() == js.TypeBoolean {
		return res.Bool(), nil
	}
	return res.Truthy(), nil
}
