//go:build fwdev && js && wasm

package devtools

import (
	"strconv"
	"syscall/js"
)

// --- 1. Chrome DevTools Performance Panel Extensibility API ---

func safePerfNow(perf js.Value) (ms float64) {
	defer func() {
		if recover() != nil {
			ms = 0
		}
	}()
	return perf.Call("now").Float()
}

func normalizeDevToolsColor(color string) string {
	switch color {
	case "primary", "primary-light", "primary-dark",
		"secondary", "secondary-light", "secondary-dark",
		"tertiary", "tertiary-light", "tertiary-dark",
		"error":
		return color
	default:
		return "primary"
	}
}

func isJSObject(v js.Value) bool {
	return !v.IsUndefined() && !v.IsNull() && v.Type() == js.TypeObject
}

func isJSWeakMapKey(v js.Value) bool {
	if v.IsUndefined() || v.IsNull() {
		return false
	}
	t := v.Type()
	return t == js.TypeObject || t == js.TypeFunction
}

func jsStr(v js.Value) string {
	if v.IsUndefined() || v.IsNull() {
		return ""
	}
	if v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}

func jsNum(v js.Value) float64 {
	if v.Type() != js.TypeNumber {
		return 0
	}
	return v.Float()
}

func formatBytesMB(bytes float64) string {
	return strconv.FormatFloat(bytes/(1024*1024), 'f', 2, 64)
}

func removeDOMNode(node js.Value) {
	defer func() { _ = recover() }()
	if !isJSObject(node) {
		return
	}
	if node.Get("remove").Type() == js.TypeFunction {
		node.Call("remove")
		return
	}
	parent := node.Get("parentNode")
	if isJSObject(parent) && parent.Get("removeChild").Type() == js.TypeFunction {
		parent.Call("removeChild", node)
	}
}

func safeCall(target js.Value, method string, args ...any) {
	defer func() { _ = recover() }()
	if !isJSObject(target) || target.Get(method).Type() != js.TypeFunction {
		return
	}
	target.Call(method, args...)
}
