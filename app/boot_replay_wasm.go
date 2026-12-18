//go:build js && wasm

package app

import (
	"context"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

// ReplayBootEvents drains any pre-boot user input events buffered by
// BootReplayScript via window.__FW_BOOT_DRAIN__() and dispatches synthetic
// bubbling, cancelable DOM events in chronological order onto their live
// targets so the Go eventManager handles them seamlessly.
//
// All JS boundary reads and dispatches are guarded so ReplayBootEvents never
// panics even in restricted or headless browser environments.
func ReplayBootEvents() (stats BootReplayStats) {
	defer func() {
		_ = recover()
	}()

	g := js.Global()
	if g.IsUndefined() || g.IsNull() {
		return stats
	}

	win, panicVal := jsutil.SafeGet(g, "window")
	if panicVal != nil || win.IsUndefined() || win.IsNull() {
		win = g
	}
	doc, panicVal := jsutil.SafeGet(g, "document")
	if panicVal != nil || doc.IsUndefined() || doc.IsNull() {
		return stats
	}

	drainFn, panicVal := jsutil.SafeGet(win, "__FW_BOOT_DRAIN__")
	if panicVal != nil || drainFn.Type() != js.TypeFunction {
		return stats
	}

	rawEvents := drainFn.Invoke()
	if rawEvents.Type() != js.TypeObject || rawEvents.IsNull() {
		return stats
	}

	n := rawEvents.Length()
	if n <= 0 {
		return stats
	}

	for i := 0; i < n; i++ {
		if replaySingleBootEvent(g, doc, rawEvents.Index(i)) {
			stats.Replayed++
		} else {
			stats.Dropped++
		}
	}
	return stats
}

// OnMountReplayBootEvents drains and replays pre-boot user input events. It
// matches the app.WithOnMount callback signature so applications can enable
// pre-boot event replay in a single line:
//
//	app.WithOnMount(app.OnMountReplayBootEvents)
func OnMountReplayBootEvents(_ context.Context) {
	ReplayBootEvents()
}

func replaySingleBootEvent(g, doc, item js.Value) (replayed bool) {
	defer func() {
		if recover() != nil {
			replayed = false
		}
	}()

	rec, storedTarget := readBootEventRecord(item)
	if rec.Type == "" {
		return false
	}

	target := resolveBootEventTarget(doc, storedTarget, rec)
	if target.IsUndefined() || target.IsNull() {
		return false
	}

	if rec.Type == "input" || rec.Type == "change" {
		syncBootFormControlState(target, rec)
	}

	ev := constructBootReplayEvent(g, rec)
	if ev.IsUndefined() || ev.IsNull() {
		return false
	}

	target.Call("dispatchEvent", ev)
	return true
}

func readBootEventRecord(item js.Value) (BootEventRecord, js.Value) {
	var rec BootEventRecord
	if item.Type() != js.TypeObject || item.IsNull() {
		return rec, js.Undefined()
	}
	rec.Type = jsStringProp(item, "type")
	rec.FWScope = jsStringProp(item, "fw")
	rec.ID = jsStringProp(item, "id")
	rec.Key = jsStringProp(item, "key")
	rec.Value = jsStringProp(item, "value")
	rec.Checked = jsBoolProp(item, "checked")
	rec.CtrlKey = jsBoolProp(item, "ctrlKey")
	rec.MetaKey = jsBoolProp(item, "metaKey")
	rec.ShiftKey = jsBoolProp(item, "shiftKey")
	rec.AltKey = jsBoolProp(item, "altKey")
	target, _ := jsutil.SafeGet(item, "target")
	return rec, target
}

func resolveBootEventTarget(doc, storedTarget js.Value, rec BootEventRecord) js.Value {
	if isConnectedDispatchTarget(storedTarget) {
		return storedTarget
	}
	if rec.FWScope != "" {
		qFn, panicVal := jsutil.SafeGet(doc, "querySelector")
		if panicVal == nil && qFn.Type() == js.TypeFunction {
			el := doc.Call("querySelector", `[data-fw="`+escapeCSSAttrValue(rec.FWScope)+`"]`)
			if isConnectedDispatchTarget(el) {
				return el
			}
		}
	}
	if rec.ID != "" {
		byIDFn, panicVal := jsutil.SafeGet(doc, "getElementById")
		if panicVal == nil && byIDFn.Type() == js.TypeFunction {
			el := doc.Call("getElementById", rec.ID)
			if isConnectedDispatchTarget(el) {
				return el
			}
		}
	}
	return js.Undefined()
}

func isConnectedDispatchTarget(v js.Value) bool {
	if v.Type() != js.TypeObject || v.IsNull() {
		return false
	}
	connected, panicVal := jsutil.SafeGet(v, "isConnected")
	if panicVal != nil || connected.Type() != js.TypeBoolean || !connected.Bool() {
		return false
	}
	dispatchFn, panicVal := jsutil.SafeGet(v, "dispatchEvent")
	return panicVal == nil && dispatchFn.Type() == js.TypeFunction
}

func syncBootFormControlState(target js.Value, rec BootEventRecord) {
	tag := strings.ToUpper(jsStringProp(target, "tagName"))
	switch tag {
	case "INPUT":
		inputType := strings.ToLower(jsStringProp(target, "type"))
		switch inputType {
		case "checkbox", "radio":
			if cur, panicVal := jsutil.SafeGet(target, "checked"); panicVal == nil && cur.Type() == js.TypeBoolean && cur.Bool() != rec.Checked {
				_ = jsutil.SafeSet(target, "checked", rec.Checked)
			}
		case "file":
			// File inputs cannot have their value assigned programmatically.
		default:
			if cur, panicVal := jsutil.SafeGet(target, "value"); panicVal == nil && cur.Type() == js.TypeString && cur.String() != rec.Value {
				_ = jsutil.SafeSet(target, "value", rec.Value)
			}
		}
	case "TEXTAREA", "SELECT":
		if cur, panicVal := jsutil.SafeGet(target, "value"); panicVal == nil && cur.Type() == js.TypeString && cur.String() != rec.Value {
			_ = jsutil.SafeSet(target, "value", rec.Value)
		}
	}
}

func constructBootReplayEvent(g js.Value, rec BootEventRecord) js.Value {
	objCtor, panicVal := jsutil.SafeGet(g, "Object")
	if panicVal != nil || objCtor.Type() != js.TypeFunction {
		return js.Undefined()
	}
	initDict := objCtor.New()
	initDict.Set("bubbles", true)
	initDict.Set("cancelable", true)
	initDict.Set("composed", true)

	switch rec.Type {
	case "click":
		initDict.Set("ctrlKey", rec.CtrlKey)
		initDict.Set("metaKey", rec.MetaKey)
		initDict.Set("shiftKey", rec.ShiftKey)
		initDict.Set("altKey", rec.AltKey)
		if ctor, p := jsutil.SafeGet(g, "MouseEvent"); p == nil && ctor.Type() == js.TypeFunction {
			return ctor.New(rec.Type, initDict)
		}
	case "keydown":
		initDict.Set("key", rec.Key)
		initDict.Set("ctrlKey", rec.CtrlKey)
		initDict.Set("metaKey", rec.MetaKey)
		initDict.Set("shiftKey", rec.ShiftKey)
		initDict.Set("altKey", rec.AltKey)
		if ctor, p := jsutil.SafeGet(g, "KeyboardEvent"); p == nil && ctor.Type() == js.TypeFunction {
			return ctor.New(rec.Type, initDict)
		}
	}

	if ctor, p := jsutil.SafeGet(g, "Event"); p == nil && ctor.Type() == js.TypeFunction {
		return ctor.New(rec.Type, initDict)
	}
	return js.Undefined()
}

func jsStringProp(obj js.Value, prop string) string {
	v, panicVal := jsutil.SafeGet(obj, prop)
	if panicVal != nil || v.Type() != js.TypeString {
		return ""
	}
	return v.String()
}

func jsBoolProp(obj js.Value, prop string) bool {
	v, panicVal := jsutil.SafeGet(obj, prop)
	if panicVal != nil || v.Type() != js.TypeBoolean {
		return false
	}
	return v.Bool()
}
