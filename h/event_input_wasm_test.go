//go:build js && wasm

package h_test

import (
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestEventInputWasm(t *testing.T) {
	obj := func(kv ...any) js.Value {
		o := js.Global().Get("Object").New()
		for i := 0; i < len(kv); i += 2 {
			o.Set(kv[i].(string), kv[i+1])
		}
		return o
	}
	tests := []struct {
		name         string
		ev           js.Value
		wantData     string
		wantInputTyp string
	}{
		{"insert", obj("data", "a", "inputType", "insertText"), "a", "insertText"},
		{"null data", obj("data", nil, "inputType", "deleteContentBackward"), "", "deleteContentBackward"},
		{"missing", obj(), "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := h.NewEvent(view.EventData{RawVal: tc.ev})
			if got := e.InputData(); got != tc.wantData {
				t.Errorf("InputData: got %q, want %q", got, tc.wantData)
			}
			if got := e.InputType(); got != tc.wantInputTyp {
				t.Errorf("InputType: got %q, want %q", got, tc.wantInputTyp)
			}
		})
	}
	if got := h.NewEvent(view.EventData{}).InputData(); got != "" {
		t.Errorf("zero Event InputData: got %q, want empty", got)
	}
}
