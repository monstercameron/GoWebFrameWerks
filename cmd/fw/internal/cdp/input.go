package cdp

import (
	"context"
	"encoding/json"
	"strings"
)

// Key modifier bits of Input.dispatchKeyEvent and Input.dispatchMouseEvent.
const (
	ModAlt   = 1
	ModCtrl  = 2
	ModMeta  = 4
	ModShift = 8
)

// InsertText inserts text into the focused element as one insertText input,
// the way an IME commit or a paste does. It sends no key events.
func (s *Session) InsertText(ctx context.Context, text string) error {
	return s.Call(ctx, "Input.insertText", map[string]any{"text": text}, nil)
}

// SetIMEComposition updates the composition string of the focused element, as
// an input method does while the user types. A later InsertText commits it.
func (s *Session) SetIMEComposition(ctx context.Context, text string, selectionStart, selectionEnd int) error {
	return s.Call(ctx, "Input.imeSetComposition", map[string]any{
		"text": text, "selectionStart": selectionStart, "selectionEnd": selectionEnd,
	}, nil)
}

// TouchPoint is one finger of a touch event, in viewport CSS pixels.
type TouchPoint struct {
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	ID int     `json:"id"`
}

// DispatchTouch sends one trusted touch event. typ is touchStart, touchMove,
// touchEnd or touchCancel. A touchEnd or touchCancel takes the fingers that
// remain down, which is none for a single-finger gesture.
func (s *Session) DispatchTouch(ctx context.Context, typ string, points []TouchPoint) error {
	if points == nil {
		points = []TouchPoint{}
	}
	return s.Call(ctx, "Input.dispatchTouchEvent", map[string]any{"type": typ, "touchPoints": points}, nil)
}

// SetTouchEmulation turns touch event support on or off for the page. Touch
// events from DispatchTouch need it on.
func (s *Session) SetTouchEmulation(ctx context.Context, enabled bool, maxPoints int) error {
	params := map[string]any{"enabled": enabled}
	if enabled && maxPoints > 0 {
		params["maxTouchPoints"] = maxPoints
	}
	return s.Call(ctx, "Emulation.setTouchEmulationEnabled", params, nil)
}

// GrantPermissions grants browser permissions such as "clipboardReadWrite" and
// "clipboardSanitizedWrite" to origin without a prompt. Permissions are a
// browser-level setting, so the call goes through the root session.
func (c *Client) GrantPermissions(ctx context.Context, origin string, permissions []string) error {
	return c.Browser().Call(ctx, "Browser.grantPermissions", map[string]any{
		"origin": origin, "permissions": permissions,
	}, nil)
}

// RemoteObject is a handle on a value that lives in the page.
type RemoteObject struct {
	// Type and Subtype follow Runtime.RemoteObject; a DOM element has Subtype "node".
	Type    string
	Subtype string
	// ObjectID is empty for values that have no identity, such as null and strings.
	ObjectID string
	// Value holds the JSON value of a primitive, or of any value read by value.
	Value json.RawMessage
	// Exception is the exception text when the evaluation threw.
	Exception string
}

type remoteObjectWire struct {
	Type     string          `json:"type"`
	Subtype  string          `json:"subtype"`
	ObjectID string          `json:"objectId"`
	Value    json.RawMessage `json:"value"`
}

type exceptionWire struct {
	Text      string `json:"text"`
	Exception struct {
		Description string `json:"description"`
	} `json:"exception"`
}

func (e *exceptionWire) text() string {
	if e == nil {
		return ""
	}
	if d := strings.TrimSpace(e.Exception.Description); d != "" {
		return d
	}
	return e.Text
}

// EvaluateObject runs expression and returns a handle on its result instead of
// a copy, so DOM elements can be passed to the DOM and Runtime methods below.
// Handles belong to group and are freed together by ReleaseObjectGroup.
func (s *Session) EvaluateObject(ctx context.Context, expression, group string) (RemoteObject, error) {
	var out struct {
		Result           remoteObjectWire `json:"result"`
		ExceptionDetails *exceptionWire   `json:"exceptionDetails"`
	}
	err := s.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression": expression, "objectGroup": group, "returnByValue": false,
	}, &out)
	if err != nil {
		return RemoteObject{}, err
	}
	return RemoteObject{
		Type: out.Result.Type, Subtype: out.Result.Subtype, ObjectID: out.Result.ObjectID,
		Value: out.Result.Value, Exception: out.ExceptionDetails.text(),
	}, nil
}

// CallFunctionOn calls the JavaScript function declaration with the object
// behind objectID as this and returns the result by value. Each of args is a
// JSON-encodable value, or an ObjectArg to pass another page object.
func (s *Session) CallFunctionOn(ctx context.Context, objectID, declaration string, awaitPromise bool, args ...any) (RemoteObject, error) {
	wire := make([]map[string]any, 0, len(args))
	for _, a := range args {
		if h, ok := a.(ObjectArg); ok {
			wire = append(wire, map[string]any{"objectId": string(h)})
			continue
		}
		wire = append(wire, map[string]any{"value": a})
	}
	var out struct {
		Result           remoteObjectWire `json:"result"`
		ExceptionDetails *exceptionWire   `json:"exceptionDetails"`
	}
	err := s.Call(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId": objectID, "functionDeclaration": declaration,
		"arguments": wire, "returnByValue": true, "awaitPromise": awaitPromise,
	}, &out)
	if err != nil {
		return RemoteObject{}, err
	}
	return RemoteObject{
		Type: out.Result.Type, Subtype: out.Result.Subtype, ObjectID: out.Result.ObjectID,
		Value: out.Result.Value, Exception: out.ExceptionDetails.text(),
	}, nil
}

// ObjectArg passes the object with this ID as an argument of CallFunctionOn.
type ObjectArg string

// ReleaseObjectGroup frees every handle EvaluateObject and ResolveNode created in group.
func (s *Session) ReleaseObjectGroup(ctx context.Context, group string) error {
	return s.Call(ctx, "Runtime.releaseObjectGroup", map[string]any{"objectGroup": group}, nil)
}

// Quad is the four corners of a box as x0,y0 .. x3,y3, in viewport CSS pixels.
type Quad [8]float64

// Center returns the centre of the quad's corners.
func (q Quad) Center() (x, y float64) {
	for i := 0; i < 8; i += 2 {
		x += q[i]
		y += q[i+1]
	}
	return x / 4, y / 4
}

// Area returns the area of the quad by the shoelace formula, always positive.
func (q Quad) Area() float64 {
	var sum float64
	for i := 0; i < 8; i += 2 {
		j := (i + 2) % 8
		sum += q[i]*q[j+1] - q[j]*q[i+1]
	}
	if sum < 0 {
		sum = -sum
	}
	return sum / 2
}

// ContentQuads returns the boxes of the element behind objectID, after
// transforms, in viewport coordinates. An element with no layout box (display
// none, detached) has none.
func (s *Session) ContentQuads(ctx context.Context, objectID string) ([]Quad, error) {
	var out struct {
		Quads []Quad `json:"quads"`
	}
	if err := s.Call(ctx, "DOM.getContentQuads", map[string]any{"objectId": objectID}, &out); err != nil {
		return nil, err
	}
	return out.Quads, nil
}

// ScrollIntoViewIfNeeded scrolls the element behind objectID into the viewport.
func (s *Session) ScrollIntoViewIfNeeded(ctx context.Context, objectID string) error {
	return s.Call(ctx, "DOM.scrollIntoViewIfNeeded", map[string]any{"objectId": objectID}, nil)
}

// FocusNode focuses the element behind objectID.
func (s *Session) FocusNode(ctx context.Context, objectID string) error {
	return s.Call(ctx, "DOM.focus", map[string]any{"objectId": objectID}, nil)
}

// NodeAtPoint returns the backend node of the topmost element at the viewport
// point, the one a real pointer would reach. ok is false when nothing is there.
func (s *Session) NodeAtPoint(ctx context.Context, x, y int) (backendNodeID int, ok bool, err error) {
	var out struct {
		BackendNodeID int `json:"backendNodeId"`
	}
	err = s.Call(ctx, "DOM.getNodeForLocation", map[string]any{
		"x": x, "y": y, "includeUserAgentShadowDOM": false,
	}, &out)
	if err != nil {
		return 0, false, err
	}
	return out.BackendNodeID, out.BackendNodeID != 0, nil
}

// ResolveNode returns a handle on the node with backendNodeID, owned by group.
func (s *Session) ResolveNode(ctx context.Context, backendNodeID int, group string) (string, error) {
	var out struct {
		Object remoteObjectWire `json:"object"`
	}
	err := s.Call(ctx, "DOM.resolveNode", map[string]any{"backendNodeId": backendNodeID, "objectGroup": group}, &out)
	if err != nil {
		return "", err
	}
	return out.Object.ObjectID, nil
}

// DispatchWheel sends one trusted mouse wheel event at the viewport point.
// deltaX and deltaY are the scroll distance in CSS pixels, positive for right and down.
func (s *Session) DispatchWheel(ctx context.Context, x, y, deltaX, deltaY float64) error {
	return s.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseWheel", "x": x, "y": y, "deltaX": deltaX, "deltaY": deltaY,
	}, nil)
}
