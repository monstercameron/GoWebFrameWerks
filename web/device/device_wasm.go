//go:build js && wasm

package device

import (
	"context"
	"errors"

	"strings"
	"sync"

	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"

	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

type promiseResult struct {
	val js.Value
	err error
}

func awaitPromise(ctx context.Context, p js.Value) (js.Value, error) {
	devhook.AssertNotInEventDispatch(ctx, "device.awaitPromise")
	if jsutil.InEventDispatch(ctx) {
		suppressUnhandledPromise(p)
		return js.Undefined(), jsutil.ErrBlockingInEventHandler
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return js.Undefined(), err
	}
	if p.IsUndefined() || p.IsNull() || (p.Type() != js.TypeObject && p.Type() != js.TypeFunction) || !hasJSFunction(p, "then") {
		return js.Undefined(), ErrUnavailable
	}
	ch := make(chan promiseResult, 1)
	var sendOnce sync.Once
	send := func(res promiseResult) {
		sendOnce.Do(func() {
			ch <- res
		})
	}
	var thenFn, catchFn js.Func
	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var v js.Value
		if len(args) > 0 {
			v = args[0]
		}
		send(promiseResult{val: v})
		return nil
	})
	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var reason js.Value
		if len(args) > 0 {
			reason = args[0]
		}
		send(promiseResult{err: jsValueError(reason)})
		return nil
	})
	if _, callErr := safeCallDeviceJS(p, "then", thenFn, catchFn); callErr != nil {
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

func jsValueError(v js.Value) error {
	if v.IsUndefined() || v.IsNull() {
		return errors.New("device: promise rejected")
	}
	if v.Type() == js.TypeObject || v.Type() == js.TypeFunction {
		if nameVal, err := safeGetJS(v, "name"); err == nil && nameVal.Type() == js.TypeString {
			switch nameVal.String() {
			case "NotAllowedError", "SecurityError":
				return ErrPermissionDenied
			}
		}
		if msgVal, err := safeGetJS(v, "message"); err == nil && msgVal.Type() == js.TypeString && msgVal.String() != "" {
			return classifyDeviceErrorMessage(msgVal.String())
		}
	}
	return classifyDeviceErrorMessage(v.String())
}

func classifyDeviceErrorMessage(msg string) error {
	if strings.Contains(msg, "NotAllowedError") || strings.Contains(msg, "SecurityError") {
		return ErrPermissionDenied
	}
	if msg == "" {
		return errors.New("device: browser API error")
	}
	return errors.New("device: " + msg)
}

func classifyInteropErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, interop.ErrUnavailable) {
		return ErrUnavailable
	}
	var jsErr js.Error
	if errors.As(err, &jsErr) {
		return jsValueError(jsErr.Value)
	}
	return classifyDeviceErrorMessage(err.Error())
}

func panicValToDeviceError(r any) error {
	if r == nil {
		return nil
	}
	switch v := r.(type) {
	case js.Error:
		return jsValueError(v.Value)
	case js.Value:
		return jsValueError(v)
	case error:
		return classifyInteropErr(v)
	case string:
		return classifyDeviceErrorMessage(v)
	default:
		return errors.New("device: browser API invocation failed")
	}
}
