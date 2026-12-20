//go:build js && wasm

package device

import (
	"context"

	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

type geoResult struct {
	pos GeoPosition
	err error
}

func parseGeoPositionJS(arg js.Value) GeoPosition {
	var pos GeoPosition
	if arg.IsUndefined() || arg.IsNull() {
		return pos
	}
	if coords, err := safeGetJS(arg, "coords"); err == nil && !coords.IsUndefined() && !coords.IsNull() {
		if v, err := safeGetJS(coords, "latitude"); err == nil && v.Type() == js.TypeNumber {
			pos.Lat = v.Float()
		}
		if v, err := safeGetJS(coords, "longitude"); err == nil && v.Type() == js.TypeNumber {
			pos.Lng = v.Float()
		}
		if v, err := safeGetJS(coords, "accuracy"); err == nil && v.Type() == js.TypeNumber {
			pos.Accuracy = v.Float()
		}
	}
	if ts, err := safeGetJS(arg, "timestamp"); err == nil && ts.Type() == js.TypeNumber {
		pos.Timestamp = int64(ts.Float())
	}
	return pos
}

func parseGeoErrorJS(arg js.Value) error {
	if arg.IsUndefined() || arg.IsNull() {
		return ErrUnavailable
	}
	if code, err := safeGetJS(arg, "code"); err == nil && code.Type() == js.TypeNumber && code.Int() == 1 {
		return ErrPermissionDenied
	}
	return jsValueError(arg)
}

func geoOptionsToJS(opts GeoOptions) (js.Value, bool) {
	objCtor, err := safeGetJS(nil, "Object")
	if err != nil || objCtor.Type() != js.TypeFunction {
		return js.Undefined(), false
	}
	jsOpts, err := safeNewDeviceJS(objCtor)
	if err != nil {
		return js.Undefined(), false
	}
	if opts.EnableHighAccuracy {
		_ = safeSetJS(jsOpts, "enableHighAccuracy", true)
	}
	if opts.Timeout > 0 {
		_ = safeSetJS(jsOpts, "timeout", opts.Timeout.Milliseconds())
	}
	if opts.MaximumAge > 0 {
		_ = safeSetJS(jsOpts, "maximumAge", opts.MaximumAge.Milliseconds())
	}
	return jsOpts, true
}

// CurrentPosition requests the current position via navigator.geolocation.getCurrentPosition.
func CurrentPosition(ctx context.Context) (GeoPosition, error) {
	devhook.AssertNotInEventDispatch(ctx, "device.CurrentPosition")
	if jsutil.InEventDispatch(ctx) {
		return GeoPosition{}, jsutil.ErrBlockingInEventHandler
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return GeoPosition{}, err
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		return GeoPosition{}, err
	}
	geo, err := safeGetJS(nav, "geolocation")
	if err != nil {
		return GeoPosition{}, err
	}
	if geo.IsUndefined() || geo.IsNull() || !hasJSFunction(geo, "getCurrentPosition") {
		return GeoPosition{}, ErrUnavailable
	}

	ch := make(chan geoResult, 1)
	var sendOnce sync.Once
	send := func(res geoResult) {
		sendOnce.Do(func() {
			ch <- res
		})
	}
	var successFn, errFn js.Func
	successFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var arg js.Value
		if len(args) > 0 {
			arg = args[0]
		}
		send(geoResult{pos: parseGeoPositionJS(arg)})
		return nil
	})
	errFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		var arg js.Value
		if len(args) > 0 {
			arg = args[0]
		}
		send(geoResult{err: parseGeoErrorJS(arg)})
		return nil
	})

	if _, callErr := safeCallDeviceJS(geo, "getCurrentPosition", successFn, errFn); callErr != nil {
		successFn.Release()
		errFn.Release()
		return GeoPosition{}, callErr
	}

	select {
	case res := <-ch:
		successFn.Release()
		errFn.Release()
		return res.pos, res.err
	case <-ctx.Done():
		go func() {
			<-ch
			successFn.Release()
			errFn.Release()
		}()
		return GeoPosition{}, ctx.Err()
	}
}

// WatchPosition watches geographic position updates via navigator.geolocation.watchPosition,
// calling clearWatch and releasing JS callbacks on stop(), ctx.Done(), or rx.Owner disposal.
func WatchPosition(ctx context.Context, opts GeoOptions, onPos func(GeoPosition), onErr func(error)) (stop func()) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			if onErr != nil {
				onErr(err)
			}
			return func() {}
		}
	}
	if scopeClosed(ctx) {
		return func() {}
	}
	nav, err := navigatorGlobalSafe()
	if err != nil {
		if onErr != nil {
			onErr(err)
		}
		return func() {}
	}
	geo, err := safeGetJS(nav, "geolocation")
	if err != nil {
		if onErr != nil {
			onErr(err)
		}
		return func() {}
	}
	if geo.IsUndefined() || geo.IsNull() || !hasJSFunction(geo, "watchPosition") {
		if onErr != nil {
			onErr(ErrUnavailable)
		}
		return func() {}
	}

	var stopped atomic.Bool
	successFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if stopped.Load() || onPos == nil {
			return nil
		}
		var arg js.Value
		if len(args) > 0 {
			arg = args[0]
		}
		onPos(parseGeoPositionJS(arg))
		return nil
	})
	errFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if stopped.Load() || onErr == nil {
			return nil
		}
		var arg js.Value
		if len(args) > 0 {
			arg = args[0]
		}
		onErr(parseGeoErrorJS(arg))
		return nil
	})

	var watchID js.Value
	var callErr error
	if jsOpts, ok := geoOptionsToJS(opts); ok {
		watchID, callErr = safeCallDeviceJS(geo, "watchPosition", successFn, errFn, jsOpts)
	} else {
		watchID, callErr = safeCallDeviceJS(geo, "watchPosition", successFn, errFn)
	}
	if callErr != nil {
		stopped.Store(true)
		successFn.Release()
		errFn.Release()
		if onErr != nil {
			onErr(callErr)
		}
		return func() {}
	}

	return bindCleanup(ctx, func() {
		stopped.Store(true)
		if hasJSFunction(geo, "clearWatch") {
			_, _ = safeCallDeviceJS(geo, "clearWatch", watchID)
		}
		successFn.Release()
		errFn.Release()
	})
}
