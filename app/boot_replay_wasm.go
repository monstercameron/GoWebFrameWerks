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

	entries := make([]resolvedBootEvent, n)
	plan := make([]bootReplayPlanItem, n)
	var forms []js.Value
	var fallbackTargets []js.Value
	var fallbackStartedEmpty []bool

	for i := 0; i < n; i++ {
		rec, storedTarget := readBootEventRecord(rawEvents.Index(i))
		if rec.Type == "" {
			continue
		}
		target, isOriginal := resolveBootEventTarget(doc, storedTarget, rec)
		if target.IsUndefined() || target.IsNull() {
			continue
		}
		// A replacement element loads by itself; replaying the old element's
		// load or error onto it would report it twice, or wrongly.
		if !isOriginal && isBootResourceEvent(rec.Type) {
			continue
		}
		entries[i] = resolvedBootEvent{
			rec:        rec,
			target:     target,
			isOriginal: isOriginal,
			valid:      true,
		}
		plan[i] = buildBootReplayPlanItem(rec, target, &forms)
		if !isOriginal && (rec.Type == "input" || rec.Type == "change") {
			recordFallbackTargetEmptyState(target, &fallbackTargets, &fallbackStartedEmpty)
		}
	}

	for i := 0; i < n; i++ {
		if !entries[i].valid {
			stats.Dropped++
			continue
		}
		if shouldSkipBootReplayItem(plan, i) {
			continue
		}
		allowValueRestore := !entries[i].isOriginal && lookupFallbackTargetEmptyState(entries[i].target, fallbackTargets, fallbackStartedEmpty)
		if dispatchResolvedBootEvent(g, entries[i], allowValueRestore) {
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

type resolvedBootEvent struct {
	rec        BootEventRecord
	target     js.Value
	isOriginal bool
	valid      bool
}

func internJSNode(nodes *[]js.Value, v js.Value) int {
	if v.IsUndefined() || v.IsNull() || v.Type() != js.TypeObject {
		return 0
	}
	for i, existing := range *nodes {
		if existing.Equal(v) {
			return i + 1
		}
	}
	*nodes = append(*nodes, v)
	return len(*nodes)
}

func recordFallbackTargetEmptyState(target js.Value, targets *[]js.Value, emptyStates *[]bool) {
	for _, existing := range *targets {
		if existing.Equal(target) {
			return
		}
	}
	cur, panicVal := jsutil.SafeGet(target, "value")
	isEmpty := panicVal == nil && cur.Type() == js.TypeString && cur.String() == ""
	*targets = append(*targets, target)
	*emptyStates = append(*emptyStates, isEmpty)
}

func lookupFallbackTargetEmptyState(target js.Value, targets []js.Value, emptyStates []bool) bool {
	for i, existing := range targets {
		if existing.Equal(target) {
			return emptyStates[i]
		}
	}
	return false
}

func buildBootReplayPlanItem(rec BootEventRecord, target js.Value, forms *[]js.Value) (item bootReplayPlanItem) {
	defer func() {
		_ = recover()
	}()

	tag := strings.ToUpper(jsStringProp(target, "tagName"))
	inputType := strings.ToLower(jsStringProp(target, "type"))
	item = bootReplayPlanItem{
		Type:      rec.Type,
		TargetTag: tag,
		InputType: inputType,
	}

	switch rec.Type {
	case "submit":
		item.FormGroupID = internJSNode(forms, target)
	case "click":
		if tag == "LABEL" {
			if ctrl, panicVal := jsutil.SafeGet(target, "control"); panicVal == nil && ctrl.Type() == js.TypeObject && !ctrl.IsNull() {
				item.LabelCtrlTag = strings.ToUpper(jsStringProp(ctrl, "tagName"))
				item.LabelCtrlType = strings.ToLower(jsStringProp(ctrl, "type"))
			}
		}
		if ctrl := resolveSubmitControl(target, tag, inputType); ctrl.Type() == js.TypeObject && !ctrl.IsNull() {
			item.IsSubmitCtrl = true
			if formEl := resolveOwningForm(ctrl); formEl.Type() == js.TypeObject && !formEl.IsNull() {
				item.SubmitFormID = internJSNode(forms, formEl)
			}
		}
	}
	return item
}

func resolveSubmitControl(target js.Value, tag, inputType string) js.Value {
	if isSubmitControlTagType(tag, inputType) {
		return target
	}
	closestFn, panicVal := jsutil.SafeGet(target, "closest")
	if panicVal != nil || closestFn.Type() != js.TypeFunction {
		return js.Undefined()
	}
	ctrl := target.Call("closest", "button, input")
	if ctrl.Type() != js.TypeObject || ctrl.IsNull() {
		return js.Undefined()
	}
	ctrlTag := strings.ToUpper(jsStringProp(ctrl, "tagName"))
	ctrlType := strings.ToLower(jsStringProp(ctrl, "type"))
	if isSubmitControlTagType(ctrlTag, ctrlType) {
		return ctrl
	}
	return js.Undefined()
}

func resolveOwningForm(ctrl js.Value) js.Value {
	if formEl, panicVal := jsutil.SafeGet(ctrl, "form"); panicVal == nil && formEl.Type() == js.TypeObject && !formEl.IsNull() {
		return formEl
	}
	closestFn, panicVal := jsutil.SafeGet(ctrl, "closest")
	if panicVal == nil && closestFn.Type() == js.TypeFunction {
		if formEl := ctrl.Call("closest", "form"); formEl.Type() == js.TypeObject && !formEl.IsNull() {
			return formEl
		}
	}
	return js.Undefined()
}

func dispatchResolvedBootEvent(g js.Value, entry resolvedBootEvent, allowFallbackValueRestore bool) (replayed bool) {
	defer func() {
		if recover() != nil {
			replayed = false
		}
	}()

	// Never overwrite .value or .checked on the still-connected original DOM
	// target — dispatch with its live DOM state so buffered snapshots never
	// truncate live typed text or flip checkbox state. Only restore state on
	// fallback-resolved targets whose original DOM element was replaced.
	if !entry.isOriginal && (entry.rec.Type == "input" || entry.rec.Type == "change") {
		syncFallbackBootFormControlState(entry.target, entry.rec, allowFallbackValueRestore)
	}

	ev := constructBootReplayEvent(g, entry.rec)
	if ev.IsUndefined() || ev.IsNull() {
		return false
	}

	entry.target.Call("dispatchEvent", ev)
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

func resolveBootEventTarget(doc, storedTarget js.Value, rec BootEventRecord) (js.Value, bool) {
	if isConnectedDispatchTarget(storedTarget) {
		return storedTarget, true
	}
	if rec.FWScope != "" {
		qFn, panicVal := jsutil.SafeGet(doc, "querySelector")
		if panicVal == nil && qFn.Type() == js.TypeFunction {
			el := doc.Call("querySelector", `[data-fw="`+escapeCSSAttrValue(rec.FWScope)+`"]`)
			if isConnectedDispatchTarget(el) {
				return el, false
			}
		}
	}
	if rec.ID != "" {
		byIDFn, panicVal := jsutil.SafeGet(doc, "getElementById")
		if panicVal == nil && byIDFn.Type() == js.TypeFunction {
			el := doc.Call("getElementById", rec.ID)
			if isConnectedDispatchTarget(el) {
				return el, false
			}
		}
	}
	return js.Undefined(), false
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

func syncFallbackBootFormControlState(target js.Value, rec BootEventRecord, allowValueRestore bool) {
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
			if allowValueRestore && rec.Value != "" {
				if cur, panicVal := jsutil.SafeGet(target, "value"); panicVal == nil && cur.Type() == js.TypeString && cur.String() != rec.Value {
					_ = jsutil.SafeSet(target, "value", rec.Value)
				}
			}
		}
	case "TEXTAREA", "SELECT":
		if allowValueRestore && rec.Value != "" {
			if cur, panicVal := jsutil.SafeGet(target, "value"); panicVal == nil && cur.Type() == js.TypeString && cur.String() != rec.Value {
				_ = jsutil.SafeSet(target, "value", rec.Value)
			}
		}
	}
}

func constructBootReplayEvent(g js.Value, rec BootEventRecord) js.Value {
	objCtor, panicVal := jsutil.SafeGet(g, "Object")
	if panicVal != nil || objCtor.Type() != js.TypeFunction {
		return js.Undefined()
	}
	initDict := objCtor.New()
	// load and error do not bubble: a bubbling copy would reach window.onload
	// and window.onerror listeners.
	initDict.Set("bubbles", !isBootResourceEvent(rec.Type))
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

func isBootResourceEvent(t string) bool { return t == "load" || t == "error" }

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
