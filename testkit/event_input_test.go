//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestEventInputAccessors(t *testing.T) {
	type got struct {
		data, inputType string
		composing       bool
	}
	tests := []struct {
		name string
		in   testkit.EventData
		want got
	}{
		{"zero", testkit.EventData{}, got{}},
		{"insert", testkit.EventData{InputData: "a", InputType: "insertText"}, got{"a", "insertText", false}},
		{"composition", testkit.EventData{InputData: "か", InputType: "insertCompositionText", IsComposing: true}, got{"か", "insertCompositionText", true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var g got
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return h.Input(h.TestID("f"), h.OnBeforeInput(func(e h.Event) {
					g = got{e.InputData(), e.InputType(), e.IsComposing()}
				}))
			})
			dom.ByTestID("f").DispatchEventData("beforeinput", tc.in)
			if g != tc.want {
				t.Fatalf("got %+v, want %+v", g, tc.want)
			}
		})
	}
}

func TestTypeSetsInputData(t *testing.T) {
	var data, typ string
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Input(h.TestID("f"), h.OnInput(func(e h.Event) { data, typ = e.InputData(), e.InputType() }))
	})
	testkit.NewUser(dom.Env()).Type(dom.ByTestID("f"), "x")
	if data != "x" || typ != "insertText" {
		t.Fatalf("got (%q, %q), want (\"x\", \"insertText\")", data, typ)
	}
}
