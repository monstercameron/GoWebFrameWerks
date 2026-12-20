//go:build js && wasm

package media

import (
	"context"
	"errors"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

type promiseResult struct {
	val js.Value
	err error
}

func awaitMediaPromise(ctx context.Context, p js.Value, onLateResolve func(js.Value)) (js.Value, error) {
	devhook.AssertNotInEventDispatch(ctx, "media.awaitMediaPromise")
	if jsutil.InEventDispatch(ctx) {
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	if err := ctx.Err(); err != nil {
		return js.Undefined(), err
	}
	if p.IsUndefined() || p.IsNull() || (p.Type() != js.TypeObject && p.Type() != js.TypeFunction) {
		return js.Undefined(), ErrUnavailable
	}
	if !hasJSFunction(p, "then") {
		return js.Undefined(), ErrUnavailable
	}

	ch := make(chan promiseResult, 1)
	var thenFn, catchFn js.Func
	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		ch <- promiseResult{val: v}
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		ch <- promiseResult{err: classifyMediaJSError(reason)}
		return nil
	})

	if _, callErr := safeCallJS(p, "then", thenFn, catchFn); callErr != nil {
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
			res := <-ch
			thenFn.Release()
			catchFn.Release()
			if res.err == nil && onLateResolve != nil && !res.val.IsUndefined() && !res.val.IsNull() {
				onLateResolve(res.val)
			}
		}()
		return js.Undefined(), ctx.Err()
	}
}

func mapDOMErrorName(name string) error {
	switch name {
	case "NotAllowedError", "SecurityError", "PermissionDeniedError":
		return ErrPermissionDenied
	case "NotFoundError", "DevicesNotFoundError":
		return ErrDeviceNotFound
	case "InvalidStateError":
		return ErrInvalidState
	case "NotSupportedError":
		return ErrUnsupportedType
	default:
		return nil
	}
}

func classifyMediaJSError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("media: browser operation failed")
	}
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		if nameVal, err := safeGetJS(v, "name"); err == nil && nameVal.Type() == js.TypeString {
			if mapped := mapDOMErrorName(nameVal.String()); mapped != nil {
				return mapped
			}
		}
		if msgVal, err := safeGetJS(v, "message"); err == nil && msgVal.Type() == js.TypeString && msgVal.String() != "" {
			return classifyMediaErrorMessage(msgVal.String())
		}
	}
	return classifyMediaErrorMessage(v.String())
}

func classifyMediaError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, interop.ErrUnavailable) {
		return ErrUnavailable
	}
	var jsErr js.Error
	if errors.As(err, &jsErr) {
		return classifyMediaJSError(jsErr.Value)
	}
	return classifyMediaErrorMessage(err.Error())
}

func classifyMediaErrorMessage(msg string) error {
	if strings.Contains(msg, "NotAllowedError") || strings.Contains(msg, "SecurityError") || strings.Contains(msg, "PermissionDeniedError") {
		return ErrPermissionDenied
	}
	if strings.Contains(msg, "NotFoundError") || strings.Contains(msg, "DevicesNotFoundError") {
		return ErrDeviceNotFound
	}
	if strings.Contains(msg, "InvalidStateError") {
		return ErrInvalidState
	}
	if strings.Contains(msg, "NotSupportedError") {
		return ErrUnsupportedType
	}
	return errors.New("media: " + msg)
}

func panicValToMediaError(r any) error {
	if r == nil {
		return nil
	}
	switch v := r.(type) {
	case js.Error:
		return classifyMediaJSError(v.Value)
	case js.Value:
		return classifyMediaJSError(v)
	case error:
		return classifyMediaError(v)
	case string:
		return classifyMediaErrorMessage(v)
	default:
		return errors.New("media: browser invocation failed")
	}
}
