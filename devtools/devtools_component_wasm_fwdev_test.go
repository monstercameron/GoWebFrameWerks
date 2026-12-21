//go:build fwdev && js && wasm

package devtools

import (
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func newComponentTestAPI(t *testing.T) js.Value {
	t.Helper()
	devhook.ResetComponents()
	t.Cleanup(devhook.ResetComponents)
	s := &wasmSession{global: js.Global()}
	t.Cleanup(func() {
		for _, f := range s.funcs {
			f.Release()
		}
	})
	obj := js.Global().Get("Object").New()
	s.installComponentAPI(obj)
	return obj
}

func TestComponentAPIListsComponents(t *testing.T) {
	obj := newComponentTestAPI(t)
	devhook.RecordComponent(10, 0, devhook.ComponentMeta{Name: "ui.HomePage", Kind: "page", File: "ui/app.go", Line: 22, Route: "/{$}"})
	devhook.RecordComponent(11, 10, devhook.ComponentMeta{Name: "CartRow", Kind: "for-row", File: "ui/app.go", Line: 63, Key: "42", HasKey: true})

	list := obj.Call("components")
	if got := list.Length(); got != 2 {
		t.Fatalf("components().length = %d, want 2", got)
	}
	home, row := list.Index(0), list.Index(1)
	if home.Get("name").String() != "ui.HomePage" || home.Get("route").String() != "/{$}" || home.Get("childCount").Int() != 1 {
		t.Errorf("home = %s, want ui.HomePage route /{$} with one child", js.Global().Get("JSON").Call("stringify", home).String())
	}
	if row.Get("ownerId").Int() != 11 || row.Get("parentId").Int() != 10 || row.Get("key").String() != "42" || !row.Get("hasKey").Bool() {
		t.Errorf("row = %s, want owner 11 under 10 with key 42", js.Global().Get("JSON").Call("stringify", row).String())
	}
	if home.Get("file").String() != "ui/app.go" || home.Get("line").Int() != 22 {
		t.Errorf("home source = %s:%d, want ui/app.go:22", home.Get("file").String(), home.Get("line").Int())
	}
	if !home.Get("key").IsUndefined() {
		t.Errorf("home.key = %v, want undefined for a component that is not a list row", home.Get("key"))
	}
}

func TestComponentAPIDetail(t *testing.T) {
	obj := newComponentTestAPI(t)
	devhook.RecordComponent(11, 0, devhook.ComponentMeta{
		Name: "CartRow", Kind: "for-row",
		Reads: func() []devhook.ComponentRead {
			return []devhook.ComponentRead{
				{Key: "cart.selected", Ref: "signal@0x1", Kind: "signal", Value: map[string]any{"ID": 42}, HasValue: true},
				{Ref: "source", Kind: "source"},
			}
		},
		Effects: func() []devhook.ComponentEffect {
			return []devhook.ComponentEffect{{Name: "comp#3", Kind: "effect", Runs: 3, LastRunMs: 5, LastDurationMs: 0.5}}
		},
	})

	d := obj.Call("component", 11)
	if d.IsNull() {
		t.Fatalf("component(11) = null, want the detail")
	}
	reads := d.Get("reads")
	if reads.Length() != 2 {
		t.Fatalf("reads.length = %d, want 2", reads.Length())
	}
	if first := reads.Index(0); first.Get("key").String() != "cart.selected" || first.Get("value").Get("ID").Int() != 42 {
		t.Errorf("first read = %s, want cart.selected with ID 42", js.Global().Get("JSON").Call("stringify", first).String())
	}
	if second := reads.Index(1); second.Get("hasValue").Bool() || !second.Get("value").IsUndefined() {
		t.Errorf("a source of unknown type must have no value")
	}
	eff := d.Get("effects").Index(0)
	if eff.Get("runs").Int() != 3 || eff.Get("lastRunMs").Float() != 5 {
		t.Errorf("effect = %s, want 3 runs at 5ms", js.Global().Get("JSON").Call("stringify", eff).String())
	}
	if d.Get("nowMs").Type() != js.TypeNumber {
		t.Errorf("nowMs is %v, want a number so the client can compute run age", d.Get("nowMs").Type())
	}

	for name, arg := range map[string]any{"unknown id": 999, "not a number": "11"} {
		if got := obj.Call("component", arg); !got.IsNull() {
			t.Errorf("component(%s) = %v, want null", name, got)
		}
	}
	if got := obj.Call("component"); !got.IsNull() {
		t.Errorf("component() with no argument = %v, want null", got)
	}
}

func TestComponentValueToJSTruncates(t *testing.T) {
	small := componentValueToJS(js.Global(), []int{1, 2, 3})
	if small.Length() != 3 {
		t.Errorf("small value length = %d, want 3", small.Length())
	}
	big := componentValueToJS(js.Global(), strings.Repeat("x", maxComponentValueBytes*2))
	if big.Type() != js.TypeString || !strings.HasPrefix(big.String(), "[value truncated:") {
		t.Errorf("big value = %v, want a truncation marker string", big)
	}
	bad := componentValueToJS(js.Global(), func() {})
	if bad.String() != "[unencodable value]" {
		t.Errorf("unencodable value = %q, want the marker", bad.String())
	}
}
