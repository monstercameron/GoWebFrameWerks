//go:build !js || !wasm

package testkit

import "github.com/monstercameron/GoWebFrameWerks/internal/view"

// EventData is the public event snapshot for dispatching events in a TestDOM.
// It mirrors the browser event fields that framework handlers read (pointer
// coordinates, pointer type, buttons, keys, wheel deltas) so that callers
// outside GoWebFrameWerks can build a snapshot without importing internal/view.
// Unset fields keep their zero value, as they would for a browser event.
type EventData struct {
	Value               string
	Checked             bool
	Key, Code           string
	Repeat, IsComposing bool
	// TargetEditable reports whether a keyboard event's target is editable
	// (an input, textarea, select, or a node inside a contenteditable host),
	// as h.Event.TargetEditable reads it. It is for document and window
	// dispatches when no element has focus; on a TestEl (or when an element
	// has focus in the TestDOM for a document or window key event), the
	// element decides, and an explicit true still counts.
	TargetEditable                                                                           bool
	CtrlKey, MetaKey, ShiftKey, AltKey                                                       bool
	Button, Buttons, Detail                                                                  int
	ClientX, ClientY, PageX, PageY, ScreenX, ScreenY, OffsetX, OffsetY, MovementX, MovementY float64
	PointerID                                                                                int
	PointerType                                                                              string
	Pressure                                                                                 float64
	DeltaX, DeltaY, DeltaZ                                                                   float64
	DeltaMode, TouchCount, FilesCount                                                        int
	DataText                                                                                 string
	// InputData and InputType are the data and inputType of an input or
	// beforeinput event, as h.Event.InputData and h.Event.InputType report them.
	InputData, InputType        string
	ScrollTop, ScrollLeft       float64
	PropertyName, AnimationName string
	// DataTypes is what dataTransfer.types holds, comma separated: "Files", or
	// "text/plain,text/uri-list". h.Event.DataTypes and HasFiles read it. When it
	// is empty, FilesCount and DataText say what is carried. A browser gives the
	// types during dragenter and dragover but no files and no text, so a test of
	// those events sets only DataTypes.
	DataTypes string
}

// impliedDataTypes derives the types from the content of an event whose types
// were not given.
func impliedDataTypes(d view.EventData) string {
	switch {
	case d.FilesCount > 0 && d.Type != "change":
		return "Files"
	case d.DataText != "" && d.Type != "input" && d.Type != "beforeinput":
		return "text/plain"
	}
	return ""
}

// viewData converts the public snapshot to the framework's internal event value.
// Every exported field is copied; the dispatch path fills Type and the
// prevent and stop hooks itself.
func (d EventData) viewData() view.EventData {
	return view.EventData{
		Value: d.Value, Checked: d.Checked, Key: d.Key, Code: d.Code, Repeat: d.Repeat,
		IsComposing: d.IsComposing, TargetEditable: d.TargetEditable, CtrlKey: d.CtrlKey, MetaKey: d.MetaKey, ShiftKey: d.ShiftKey, AltKey: d.AltKey,
		Button: d.Button, Buttons: d.Buttons, Detail: d.Detail, ClientX: d.ClientX, ClientY: d.ClientY,
		PageX: d.PageX, PageY: d.PageY, ScreenX: d.ScreenX, ScreenY: d.ScreenY, OffsetX: d.OffsetX, OffsetY: d.OffsetY,
		MovementX: d.MovementX, MovementY: d.MovementY, PointerID: d.PointerID, PointerType: d.PointerType,
		Pressure: d.Pressure, DeltaX: d.DeltaX, DeltaY: d.DeltaY, DeltaZ: d.DeltaZ, DeltaMode: d.DeltaMode,
		TouchCount: d.TouchCount, DataText: d.DataText, InputData: d.InputData, InputType: d.InputType, FilesCount: d.FilesCount, ScrollTop: d.ScrollTop,
		ScrollLeft: d.ScrollLeft, PropertyName: d.PropertyName, AnimationName: d.AnimationName,
		DataTypes: d.DataTypes,
	}
}

// DispatchEventData dispatches an arbitrary DOM event on the element using the
// public EventData snapshot, flushes reactive updates, and reports whether
// PreventDefault was invoked. It is the external-package form of DispatchEvent.
func (e *TestEl) DispatchEventData(name string, data EventData) bool {
	e.t.Helper()
	e.mustExist("DispatchEventData")

	prevented := e.dispatchEvent(name, data.viewData())
	e.dom.Flush()
	return prevented
}

// DispatchDocumentEventData dispatches a document-level event registered via
// h.OnDocument using the public EventData snapshot and flushes reactive updates.
func (d *TestDOM) DispatchDocumentEventData(name string, data EventData) bool {
	return d.dispatchGlobalEvent("document", name, data.viewData())
}

// DispatchWindowEventData dispatches a window-level event registered via
// h.OnWindow using the public EventData snapshot and flushes reactive updates.
func (d *TestDOM) DispatchWindowEventData(name string, data EventData) bool {
	return d.dispatchGlobalEvent("window", name, data.viewData())
}
