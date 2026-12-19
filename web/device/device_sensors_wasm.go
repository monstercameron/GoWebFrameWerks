//go:build js && wasm

package device

import (
	"context"

	"syscall/js"
)

// Gamepads returns a snapshot of connected gamepads from navigator.getGamepads().
func Gamepads() []GamepadState {
	nav, ok := navigatorGlobal()
	if !ok || nav.Get("getGamepads").Type() != js.TypeFunction {
		return nil
	}
	list := nav.Call("getGamepads")
	if list.IsUndefined() || list.IsNull() {
		return nil
	}
	n := list.Length()
	if n <= 0 {
		return nil
	}
	out := make([]GamepadState, 0, n)
	for i := 0; i < n; i++ {
		gp := list.Index(i)
		if gp.IsUndefined() || gp.IsNull() {
			continue
		}
		axesVal := gp.Get("axes")
		var axes []float64
		if !axesVal.IsUndefined() && !axesVal.IsNull() {
			an := axesVal.Length()
			axes = make([]float64, an)
			for j := 0; j < an; j++ {
				axes[j] = axesVal.Index(j).Float()
			}
		}
		btnVal := gp.Get("buttons")
		var buttons []float64
		if !btnVal.IsUndefined() && !btnVal.IsNull() {
			bn := btnVal.Length()
			buttons = make([]float64, bn)
			for j := 0; j < bn; j++ {
				b := btnVal.Index(j)
				if !b.IsUndefined() && !b.IsNull() {
					buttons[j] = b.Get("value").Float()
				}
			}
		}
		out = append(out, GamepadState{
			ID:        gp.Get("id").String(),
			Index:     gp.Get("index").Int(),
			Connected: gp.Get("connected").Bool(),
			Axes:      axes,
			Buttons:   buttons,
		})
	}
	return out
}

// Network reads a snapshot from navigator.connection.
func Network(ctx context.Context) (NetworkInfo, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return NetworkInfo{}, err
		}
	}
	nav, ok := navigatorGlobal()
	if !ok {
		return NetworkInfo{}, ErrUnavailable
	}
	conn := nav.Get("connection")
	if conn.IsUndefined() || conn.IsNull() {
		return NetworkInfo{}, ErrUnavailable
	}
	var info NetworkInfo
	if v := conn.Get("effectiveType"); v.Type() == js.TypeString {
		info.EffectiveType = v.String()
	}
	if v := conn.Get("downlink"); v.Type() == js.TypeNumber {
		info.DownlinkMbps = v.Float()
	}
	if v := conn.Get("rtt"); v.Type() == js.TypeNumber {
		info.RTTMs = v.Int()
	}
	if v := conn.Get("saveData"); v.Type() == js.TypeBoolean {
		info.SaveData = v.Bool()
	}
	return info, nil
}

// ScreenOrientation reads a snapshot from screen.orientation.
func ScreenOrientation(ctx context.Context) (ScreenOrientationInfo, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return ScreenOrientationInfo{}, err
		}
	}
	scr := js.Global().Get("screen")
	if scr.IsUndefined() || scr.IsNull() {
		return ScreenOrientationInfo{}, ErrUnavailable
	}
	orient := scr.Get("orientation")
	if orient.IsUndefined() || orient.IsNull() {
		return ScreenOrientationInfo{}, ErrUnavailable
	}
	var info ScreenOrientationInfo
	if v := orient.Get("type"); v.Type() == js.TypeString {
		info.Type = v.String()
	}
	if v := orient.Get("angle"); v.Type() == js.TypeNumber {
		info.Angle = v.Int()
	}
	return info, nil
}

// HardwareConcurrency returns navigator.hardwareConcurrency (or 1 if unavailable).
func HardwareConcurrency(_ context.Context) int {
	nav, ok := navigatorGlobal()
	if !ok {
		return 1
	}
	if v := nav.Get("hardwareConcurrency"); v.Type() == js.TypeNumber {
		if n := v.Int(); n > 0 {
			return n
		}
	}
	return 1
}

// PreferredLanguages returns navigator.languages (falling back to navigator.language).
func PreferredLanguages(_ context.Context) []string {
	nav, ok := navigatorGlobal()
	if !ok {
		return nil
	}
	langs := nav.Get("languages")
	if !langs.IsUndefined() && !langs.IsNull() {
		if lenVal := langs.Get("length"); lenVal.Type() == js.TypeNumber {
			n := lenVal.Int()
			if n > 0 {
				out := make([]string, 0, n)
				for i := 0; i < n; i++ {
					item := langs.Index(i)
					if item.Type() == js.TypeString && item.String() != "" {
						out = append(out, item.String())
					}
				}
				if len(out) > 0 {
					return out
				}
			}
		}
	}
	if lang := nav.Get("language"); lang.Type() == js.TypeString && lang.String() != "" {
		return []string{lang.String()}
	}
	return nil
}

// Vibrate invokes navigator.vibrate with patternMs.
func Vibrate(ctx context.Context, patternMs ...int) bool {
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	nav, ok := navigatorGlobal()
	if !ok || nav.Get("vibrate").Type() != js.TypeFunction {
		return false
	}
	if len(patternMs) == 0 {
		return nav.Call("vibrate", 0).Bool()
	}
	if len(patternMs) == 1 {
		ms := patternMs[0]
		if ms < 0 {
			ms = 0
		}
		return nav.Call("vibrate", ms).Bool()
	}
	arr := js.Global().Get("Array").New(len(patternMs))
	for i, ms := range patternMs {
		if ms < 0 {
			ms = 0
		}
		arr.SetIndex(i, ms)
	}
	return nav.Call("vibrate", arr).Bool()
}
