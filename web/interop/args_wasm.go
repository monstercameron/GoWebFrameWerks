//go:build js && wasm

package interop

import (
	"math"
	"syscall/js"
)

// ArgString safely extracts a string argument at idx from SafeFunc/ExposeFunc
// args without panicking on wrong JavaScript types.
func ArgString(args []any, idx int) (string, bool) {
	if idx < 0 || idx >= len(args) {
		return "", false
	}
	switch v := args[idx].(type) {
	case string:
		return v, true
	case js.Value:
		if v.Type() == js.TypeString {
			return v.String(), true
		}
		return "", false
	default:
		return "", false
	}
}

// ArgInt safely extracts an integer argument at idx from SafeFunc/ExposeFunc
// args without panicking on wrong JavaScript types or non-finite numbers.
func ArgInt(args []any, idx int) (int, bool) {
	if idx < 0 || idx >= len(args) {
		return 0, false
	}
	switch v := args[idx].(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return int(v), true
	case js.Value:
		if v.Type() != js.TypeNumber {
			return 0, false
		}
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return int(f), true
	default:
		return 0, false
	}
}

// ArgFloat safely extracts a finite float64 argument at idx from
// SafeFunc/ExposeFunc args without panicking on wrong JavaScript types.
func ArgFloat(args []any, idx int) (float64, bool) {
	if idx < 0 || idx >= len(args) {
		return 0, false
	}
	switch v := args[idx].(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case js.Value:
		if v.Type() != js.TypeNumber {
			return 0, false
		}
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// ArgBool safely extracts a boolean argument at idx from SafeFunc/ExposeFunc
// args without panicking on wrong JavaScript types.
func ArgBool(args []any, idx int) (bool, bool) {
	if idx < 0 || idx >= len(args) {
		return false, false
	}
	switch v := args[idx].(type) {
	case bool:
		return v, true
	case js.Value:
		if v.Type() == js.TypeBoolean {
			return v.Bool(), true
		}
		return false, false
	default:
		return false, false
	}
}
