package cdp

import (
	"context"
	"strings"
	"testing"
)

func TestInputWrappersSendTheRightCommands(t *testing.T) {
	record := make(chan command, 32)
	c := dialFake(t, scriptedServer(map[string]any{
		"Runtime.evaluate": map[string]any{"result": map[string]any{"type": "object", "subtype": "node", "objectId": "obj-1"}},
		"Runtime.callFunctionOn": map[string]any{
			"result": map[string]any{"type": "boolean", "value": true},
		},
		"DOM.getContentQuads":    map[string]any{"quads": [][]float64{{0, 0, 10, 0, 10, 20, 0, 20}}},
		"DOM.getNodeForLocation": map[string]any{"backendNodeId": 42},
		"DOM.resolveNode":        map[string]any{"object": map[string]any{"objectId": "obj-2"}},
	}, record))
	ctx := context.Background()
	s := c.Session("S1")

	obj, err := s.EvaluateObject(ctx, "document.body", "g")
	if err != nil || obj.ObjectID != "obj-1" || obj.Subtype != "node" {
		t.Fatalf("EvaluateObject got %+v, %v", obj, err)
	}
	res, err := s.CallFunctionOn(ctx, "obj-1", "function(h){return true}", false, "plain", ObjectArg("obj-2"))
	if err != nil || string(res.Value) != "true" {
		t.Fatalf("CallFunctionOn got %+v, %v", res, err)
	}
	quads, err := s.ContentQuads(ctx, "obj-1")
	if err != nil || len(quads) != 1 {
		t.Fatalf("ContentQuads got %v, %v", quads, err)
	}
	id, ok, err := s.NodeAtPoint(ctx, 5, 6)
	if err != nil || !ok || id != 42 {
		t.Fatalf("NodeAtPoint got %d, %v, %v", id, ok, err)
	}
	handle, err := s.ResolveNode(ctx, 42, "g")
	if err != nil || handle != "obj-2" {
		t.Fatalf("ResolveNode got %q, %v", handle, err)
	}
	steps := []error{
		s.ScrollIntoViewIfNeeded(ctx, "obj-1"),
		s.FocusNode(ctx, "obj-1"),
		s.ReleaseObjectGroup(ctx, "g"),
		s.InsertText(ctx, "hi"),
		s.SetIMEComposition(ctx, "ni", 2, 2),
		s.DispatchTouch(ctx, "touchStart", []TouchPoint{{X: 1, Y: 2}}),
		s.DispatchTouch(ctx, "touchEnd", nil),
		s.SetTouchEmulation(ctx, true, 1),
		s.SetTouchEmulation(ctx, false, 0),
		s.DispatchWheel(ctx, 3, 4, 0, 50),
		c.GrantPermissions(ctx, "http://127.0.0.1:1", []string{"clipboardReadWrite"}),
	}
	for i, err := range steps {
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}

	want := []struct{ method, session, params string }{
		{"Runtime.evaluate", "S1", `"objectGroup":"g"`},
		{"Runtime.callFunctionOn", "S1", `"arguments":[{"value":"plain"},{"objectId":"obj-2"}]`},
		{"DOM.getContentQuads", "S1", `"objectId":"obj-1"`},
		{"DOM.getNodeForLocation", "S1", `"x":5,"y":6`},
		{"DOM.resolveNode", "S1", `"backendNodeId":42`},
		{"DOM.scrollIntoViewIfNeeded", "S1", `"objectId":"obj-1"`},
		{"DOM.focus", "S1", `"objectId":"obj-1"`},
		{"Runtime.releaseObjectGroup", "S1", `"objectGroup":"g"`},
		{"Input.insertText", "S1", `"text":"hi"`},
		{"Input.imeSetComposition", "S1", `"selectionStart":2`},
		{"Input.dispatchTouchEvent", "S1", `"touchPoints":[{"x":1,"y":2,"id":0}],"type":"touchStart"`},
		{"Input.dispatchTouchEvent", "S1", `"touchPoints":[],"type":"touchEnd"`},
		{"Emulation.setTouchEmulationEnabled", "S1", `"enabled":true,"maxTouchPoints":1`},
		{"Emulation.setTouchEmulationEnabled", "S1", `"enabled":false`},
		{"Input.dispatchMouseEvent", "S1", `"type":"mouseWheel"`},
		{"Browser.grantPermissions", "", `"permissions":["clipboardReadWrite"]`},
	}
	for _, w := range want {
		got := within(t, record, w.method)
		if got.Method != w.method || got.SessionID != w.session || !strings.Contains(string(got.Params), w.params) {
			t.Errorf("got command %s on %q with %s, want %s on %q containing %s", got.Method, got.SessionID, got.Params, w.method, w.session, w.params)
		}
	}
}

func TestInputWrappersReportExceptionsAndErrors(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		for {
			cmd, ok := f.readCommand()
			if !ok {
				return
			}
			if strings.Contains(string(cmd.Params), "boom") {
				f.result(cmd.ID, map[string]any{
					"result":           map[string]any{"type": "object"},
					"exceptionDetails": map[string]any{"text": "Uncaught", "exception": map[string]any{"description": "Error: boom"}},
				})
				continue
			}
			f.send(map[string]any{"id": cmd.ID, "error": map[string]any{"code": -32000, "message": "nope"}})
		}
	})
	ctx := context.Background()
	s := c.Session("S")
	if obj, err := s.EvaluateObject(ctx, "boom", "g"); err != nil || obj.Exception != "Error: boom" {
		t.Errorf("EvaluateObject got %+v, %v; want the exception text", obj, err)
	}
	if obj, err := s.CallFunctionOn(ctx, "o", "boom", false); err != nil || obj.Exception != "Error: boom" {
		t.Errorf("CallFunctionOn got %+v, %v; want the exception text", obj, err)
	}
	if _, err := s.EvaluateObject(ctx, "x", "g"); CodeOf(err) != CodeProtocol {
		t.Errorf("EvaluateObject error = %v, want FW-CDP-PROTOCOL", err)
	}
	if _, err := s.CallFunctionOn(ctx, "o", "f", false); err == nil {
		t.Errorf("CallFunctionOn succeeded, want an error")
	}
	if _, err := s.ContentQuads(ctx, "o"); err == nil {
		t.Errorf("ContentQuads succeeded, want an error")
	}
	if _, _, err := s.NodeAtPoint(ctx, 1, 1); err == nil {
		t.Errorf("NodeAtPoint succeeded, want an error")
	}
	if _, err := s.ResolveNode(ctx, 1, "g"); err == nil {
		t.Errorf("ResolveNode succeeded, want an error")
	}
}

func TestQuad(t *testing.T) {
	q := Quad{0, 0, 10, 0, 10, 20, 0, 20}
	if x, y := q.Center(); x != 5 || y != 10 {
		t.Errorf("Center = %v, %v; want 5, 10", x, y)
	}
	if got := q.Area(); got != 200 {
		t.Errorf("Area = %v, want 200", got)
	}
	flipped := Quad{0, 0, 0, 20, 10, 20, 10, 0}
	if got := flipped.Area(); got != 200 {
		t.Errorf("Area of the reversed quad = %v, want 200", got)
	}
	if got := (Quad{}).Area(); got != 0 {
		t.Errorf("Area of an empty quad = %v, want 0", got)
	}
}
