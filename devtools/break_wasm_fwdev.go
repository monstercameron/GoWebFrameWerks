//go:build fwdev && js && wasm

package devtools

import (
	"encoding/json"
	"syscall/js"
)

// pauseGlobal names the function the dev client script defines so the debugger
// statement lives in a static, CSP-allowed script file. The wasm build never evals.
const pauseGlobal = "__FW_BREAK__"

// managedGlobal is set to true before any script runs in a page the dev server opens
// for an agent (a managed browser). The dev server injects it over CDP, which page
// CSP does not restrict. A page without it is a person's tab.
const managedGlobal = "__FW_AGENT_SESSION__"

func init() {
	setBreakPauseHook(pauseInBrowser)
	breakInPersonTab = func() bool { return !js.Global().Get(managedGlobal).Truthy() }
}

// pauseInBrowser calls the dev script's pause function. Without DevTools attached its
// debugger statement does nothing, and without the dev script (a build served by
// something other than fw dev) there is nothing to call, so the break stays a record.
func pauseInBrowser(label string, fields []FieldValue, stack []StackFrame) {
	defer func() { _ = recover() }()
	fn := js.Global().Get(pauseGlobal)
	if fn.Type() != js.TypeFunction {
		return
	}
	fn.Invoke(label, jsonToJS(js.Global(), fields, "[]"), jsonToJS(js.Global(), stack, "[]"))
}

// jsonToJS converts v to a plain JS value through JSON, using fallback JSON text when v
// marshals to null (a nil slice) or cannot be parsed.
func jsonToJS(global js.Value, v any, fallback string) js.Value {
	raw, err := json.Marshal(v)
	if err != nil || string(raw) == "null" {
		raw = []byte(fallback)
	}
	jsonObj := global.Get("JSON")
	parsed := jsonObj.Call("parse", string(raw))
	return parsed
}

// installBreakAPI adds the Break, Probe and stack calls to window.__FW_DEVTOOLS__.
func (s *wasmSession) installBreakAPI(obj js.Value) {
	global := s.global
	objCtor := global.Get("Object")

	obj.Set("breaks", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		return jsonToJS(global, Breaks(), "[]")
	}))
	obj.Set("breakPoints", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		return jsonToJS(global, BreakPoints(), "[]")
	}))
	obj.Set("resetBreaks", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		ResetBreaks()
		return nil
	}))
	obj.Set("configureBreak", s.trackFunc(func(_ js.Value, args []js.Value) any {
		res := objCtor.New()
		var cfg BreakConfig
		if len(args) == 0 || !isJSObject(args[0]) {
			res.Set("ok", false)
			res.Set("error", "configureBreak needs a {label, mode, condition, hitLimit} object")
			return res
		}
		raw := global.Get("JSON").Call("stringify", args[0])
		if raw.Type() != js.TypeString || json.Unmarshal([]byte(raw.String()), &cfg) != nil {
			res.Set("ok", false)
			res.Set("error", "configureBreak got a malformed config object")
			return res
		}
		bp, err := ConfigureBreak(cfg)
		if err != nil {
			res.Set("ok", false)
			res.Set("error", err.Error())
			return res
		}
		res.Set("ok", true)
		res.Set("breakPoint", jsonToJS(global, bp, "{}"))
		return res
	}))
	obj.Set("stack", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		return jsonToJS(global, Stacks(), "{}")
	}))

	probes := objCtor.New()
	probes.Set("enable", s.trackFunc(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 && args[0].Type() == js.TypeString {
			EnableProbes(args[0].String())
		}
		return jsonToJS(global, ProbePatterns(), "[]")
	}))
	probes.Set("disable", s.trackFunc(func(_ js.Value, args []js.Value) any {
		pattern := ""
		if len(args) > 0 && args[0].Type() == js.TypeString {
			pattern = args[0].String()
		}
		DisableProbes(pattern)
		return jsonToJS(global, ProbePatterns(), "[]")
	}))
	probes.Set("patterns", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		return jsonToJS(global, ProbePatterns(), "[]")
	}))
	probes.Set("read", s.trackFunc(func(_ js.Value, args []js.Value) any {
		label := ""
		var since uint64
		if len(args) > 0 && args[0].Type() == js.TypeString {
			label = args[0].String()
		}
		if len(args) > 1 && args[1].Type() == js.TypeNumber && args[1].Float() > 0 {
			since = uint64(args[1].Float())
		}
		return jsonToJS(global, Probes(label, since), "[]")
	}))
	probes.Set("reset", s.trackFunc(func(_ js.Value, _ []js.Value) any {
		ResetProbes()
		return nil
	}))
	obj.Set("probes", probes)
}
