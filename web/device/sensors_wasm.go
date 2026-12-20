//go:build js && wasm

package device

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func jsNumberProp(obj js.Value, prop string) float64 {
	if obj.IsUndefined() || obj.IsNull() {
		return 0
	}
	v, err := safeGetJS(obj, prop)
	if err != nil || v.IsUndefined() || v.IsNull() || v.Type() != js.TypeNumber {
		return 0
	}
	return v.Float()
}

func jsBoolProp(obj js.Value, prop string) bool {
	if obj.IsUndefined() || obj.IsNull() {
		return false
	}
	v, err := safeGetJS(obj, prop)
	if err != nil || v.IsUndefined() || v.IsNull() || v.Type() != js.TypeBoolean {
		return false
	}
	return v.Bool()
}

func windowSensorGlobal() (js.Value, bool) {
	win, err := safeGetJS(nil, "window")
	if err == nil && !win.IsUndefined() && !win.IsNull() && hasJSFunction(win, "addEventListener") {
		return win, true
	}
	g := js.Global()
	if !g.IsUndefined() && !g.IsNull() && hasJSFunction(g, "addEventListener") {
		return g, true
	}
	return js.Undefined(), false
}

// ObserveOrientation subscribes to browser "deviceorientation" events and returns
// a getter updated on each reading. Listener and js.Func cleanup are
// bound automatically to ctx.Done() and any attached rx.Owner.
func ObserveOrientation(ctx context.Context) rx.Getter[OrientationReading] {
	win, hasWin := windowSensorGlobal()
	ctor, ctorErr := safeGetJS(nil, "DeviceOrientationEvent")
	supported := hasWin && ctorErr == nil && !ctor.IsUndefined() && !ctor.IsNull()

	sig := rx.New(OrientationReading{Supported: supported})
	if !supported || scopeClosed(ctx) {
		return sig.Get
	}

	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		ev := args[0]
		if ev.IsUndefined() || ev.IsNull() {
			return nil
		}
		sig.Set(OrientationReading{
			Alpha:     jsNumberProp(ev, "alpha"),
			Beta:      jsNumberProp(ev, "beta"),
			Gamma:     jsNumberProp(ev, "gamma"),
			Absolute:  jsBoolProp(ev, "absolute"),
			Supported: true,
		})
		return nil
	})

	if _, err := safeCallDeviceJS(win, "addEventListener", "deviceorientation", cb); err != nil {
		cb.Release()
		sig.Set(OrientationReading{Supported: false})
		return sig.Get
	}

	bindCleanup(ctx, func() {
		_, _ = safeCallDeviceJS(win, "removeEventListener", "deviceorientation", cb)
		cb.Release()
	})
	return sig.Get
}

// ObserveMotion subscribes to browser "devicemotion" events and returns a
// getter updated on each reading. Listener and js.Func cleanup are
// bound automatically to ctx.Done() and any attached rx.Owner.
func ObserveMotion(ctx context.Context) rx.Getter[MotionReading] {
	win, hasWin := windowSensorGlobal()
	ctor, ctorErr := safeGetJS(nil, "DeviceMotionEvent")
	supported := hasWin && ctorErr == nil && !ctor.IsUndefined() && !ctor.IsNull()

	sig := rx.New(MotionReading{Supported: supported})
	if !supported || scopeClosed(ctx) {
		return sig.Get
	}

	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		ev := args[0]
		if ev.IsUndefined() || ev.IsNull() {
			return nil
		}
		var reading MotionReading
		reading.Supported = true
		reading.IntervalMs = jsNumberProp(ev, "interval")
		if acc, err := safeGetJS(ev, "acceleration"); err == nil && !acc.IsUndefined() && !acc.IsNull() {
			reading.AccelX = jsNumberProp(acc, "x")
			reading.AccelY = jsNumberProp(acc, "y")
			reading.AccelZ = jsNumberProp(acc, "z")
		}
		if grav, err := safeGetJS(ev, "accelerationIncludingGravity"); err == nil && !grav.IsUndefined() && !grav.IsNull() {
			reading.GravityX = jsNumberProp(grav, "x")
			reading.GravityY = jsNumberProp(grav, "y")
			reading.GravityZ = jsNumberProp(grav, "z")
		}
		if rot, err := safeGetJS(ev, "rotationRate"); err == nil && !rot.IsUndefined() && !rot.IsNull() {
			reading.RotAlpha = jsNumberProp(rot, "alpha")
			reading.RotBeta = jsNumberProp(rot, "beta")
			reading.RotGamma = jsNumberProp(rot, "gamma")
		}
		sig.Set(reading)
		return nil
	})

	if _, err := safeCallDeviceJS(win, "addEventListener", "devicemotion", cb); err != nil {
		cb.Release()
		sig.Set(MotionReading{Supported: false})
		return sig.Get
	}

	bindCleanup(ctx, func() {
		_, _ = safeCallDeviceJS(win, "removeEventListener", "devicemotion", cb)
		cb.Release()
	})
	return sig.Get
}

// RequestMotionPermission requests motion/orientation sensor permission on
// browsers that gate access (such as iOS Safari's DeviceMotionEvent.requestPermission
// and DeviceOrientationEvent.requestPermission). On browsers without a permission
// gate, it returns ("granted", nil).
func RequestMotionPermission(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	motionCtor, motionErr := safeGetJS(nil, "DeviceMotionEvent")
	needMotion := motionErr == nil && !motionCtor.IsUndefined() && !motionCtor.IsNull() && hasJSFunction(motionCtor, "requestPermission")

	orientCtor, orientErr := safeGetJS(nil, "DeviceOrientationEvent")
	needOrient := orientErr == nil && !orientCtor.IsUndefined() && !orientCtor.IsNull() && hasJSFunction(orientCtor, "requestPermission")

	if !needMotion && !needOrient {
		return string(NotificationGranted), nil
	}

	devhook.AssertNotInEventDispatch(ctx, "device.RequestMotionPermission")
	if jsutil.InEventDispatch(ctx) {
		return "", jsutil.ErrBlockingInEventHandler
	}

	result := string(NotificationGranted)
	if needMotion {
		p, err := safeCallDeviceJS(motionCtor, "requestPermission")
		if err != nil {
			return "", err
		}
		val, err := awaitPromise(ctx, p)
		if err != nil {
			return "", err
		}
		result = val.String()
		if result != string(NotificationGranted) {
			return result, nil
		}
	}
	if needOrient {
		p, err := safeCallDeviceJS(orientCtor, "requestPermission")
		if err != nil {
			return "", err
		}
		val, err := awaitPromise(ctx, p)
		if err != nil {
			return "", err
		}
		result = val.String()
	}
	return result, nil
}
