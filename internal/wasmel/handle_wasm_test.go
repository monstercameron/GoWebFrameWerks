//go:build js && wasm

package wasmel

import (
	"syscall/js"
	"testing"
)

// TestEditableEventTarget checks the js/wasm editability snapshot used by
// Shortcut's SkipEditable: text-entry controls and contenteditable descendants
// are editable, other elements are not, and a missing target falls back to the
// listener's target argument.
func TestEditableEventTarget(t *testing.T) {
	cases := []struct {
		name     string
		target   any
		fallback js.Value
		want     bool
	}{
		{name: "input", target: map[string]any{"tagName": "INPUT"}, want: true},
		{name: "textarea", target: map[string]any{"tagName": "TEXTAREA"}, want: true},
		{name: "select", target: map[string]any{"tagName": "SELECT"}, want: true},
		{name: "page_div", target: map[string]any{"tagName": "DIV", "isContentEditable": false}, want: false},
		{name: "contenteditable_descendant", target: map[string]any{"tagName": "SPAN", "isContentEditable": true}, want: true},
		{name: "fallback_editable", target: nil, fallback: js.ValueOf(map[string]any{"tagName": "TEXTAREA"}), want: true},
		{name: "no_target", target: nil, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := js.ValueOf(map[string]any{"target": tc.target})
			if tc.target == nil {
				ev = js.ValueOf(map[string]any{})
			}
			if got := editableEventTarget(ev, tc.fallback); got != tc.want {
				t.Fatalf("editableEventTarget got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestSnapshotEventDataEditableOnlyForKeys checks that the editability flag is
// captured for keyboard events and left false for other families.
func TestSnapshotEventDataEditableOnlyForKeys(t *testing.T) {
	target := js.ValueOf(map[string]any{"tagName": "INPUT"})
	cases := []struct {
		name string
		typ  string
		want bool
	}{
		{name: "keydown", typ: "keydown", want: true},
		{name: "click", typ: "click", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := js.ValueOf(map[string]any{"type": tc.typ, "target": target})
			stopped := false
			d := SnapshotEventData(ev, target, &stopped)
			if d.TargetEditable != tc.want {
				t.Fatalf("TargetEditable got %v, want %v", d.TargetEditable, tc.want)
			}
		})
	}
}

// Issue #239: click, auxclick and contextmenu are PointerEvents, so a handler
// can tell a finger from a mouse. Without the fields both stay empty.
func TestIssue239ClickHasPointerType(t *testing.T) {
	cases := []struct {
		typ      string
		fields   map[string]any
		wantID   int
		wantType string
	}{
		{"click", map[string]any{"pointerId": 7, "pointerType": "touch"}, 7, "touch"},
		{"auxclick", map[string]any{"pointerId": 1, "pointerType": "mouse"}, 1, "mouse"},
		{"contextmenu", map[string]any{"pointerId": 2, "pointerType": "pen"}, 2, "pen"},
		{"click", nil, 0, ""},
		{"mousedown", map[string]any{"pointerId": 7, "pointerType": "touch"}, 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.typ+" "+tc.wantType, func(t *testing.T) {
			target := js.ValueOf(map[string]any{"tagName": "DIV"})
			ev := js.ValueOf(map[string]any{"type": tc.typ, "target": target})
			for k, v := range tc.fields {
				ev.Set(k, v)
			}
			stopped := false
			d := SnapshotEventData(ev, target, &stopped)
			if d.PointerID != tc.wantID || d.PointerType != tc.wantType {
				t.Fatalf("pointer got (%d, %q), want (%d, %q)", d.PointerID, d.PointerType, tc.wantID, tc.wantType)
			}
		})
	}
}
