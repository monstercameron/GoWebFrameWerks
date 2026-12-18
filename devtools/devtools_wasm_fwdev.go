//go:build fwdev && js && wasm

package devtools

import (
	"context"
	"encoding/json"
	"syscall/js"
)

func init() {
	installPlatform = installWasm
}

func installWasm(_ context.Context) {
	global := js.Global()
	win := global.Get("window")
	if win.IsUndefined() || win.IsNull() {
		win = global
	}

	jsonObj := global.Get("JSON")
	parseJSON := func(b []byte, fallback js.Value) js.Value {
		if len(b) == 0 {
			return fallback
		}
		return jsonObj.Call("parse", string(b))
	}

	obj := js.Global().Get("Object").New()
	obj.Set("signals", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		sigs := Signals()
		if len(sigs) == 0 {
			return global.Get("Array").New()
		}
		b, err := json.Marshal(sigs)
		if err != nil {
			return global.Get("Array").New()
		}
		return parseJSON(b, global.Get("Array").New())
	}))

	obj.Set("causalTrace", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		trace := CausalTrace()
		if len(trace) == 0 {
			return global.Get("Array").New()
		}
		b, err := json.Marshal(trace)
		if err != nil {
			return global.Get("Array").New()
		}
		return parseJSON(b, global.Get("Array").New())
	}))

	obj.Set("lastError", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		raw := LastError()
		if len(raw) == 0 || !json.Valid(raw) {
			return js.Null()
		}
		return parseJSON(raw, js.Null())
	}))

	obj.Set("setSignal", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 2 {
			return false
		}
		key := args[0].String()
		val := jsValToGo(args[1])
		return SetSignal(key, val)
	}))

	win.Set("__FW_DEVTOOLS__", obj)
}

func jsValToGo(v js.Value) any {
	switch v.Type() {
	case js.TypeString:
		return v.String()
	case js.TypeNumber:
		return v.Float()
	case js.TypeBoolean:
		return v.Bool()
	default:
		return nil
	}
}
