//go:build !js || !wasm

package interop

import "math"

// ArgString safely extracts a string argument at idx from SafeFunc/ExposeFunc
// args without panicking on wrong types.
func ArgString(args []any, idx int) (string, bool) {
	if idx < 0 || idx >= len(args) {
		return "", false
	}
	s, ok := args[idx].(string)
	return s, ok
}

// ArgInt safely extracts an integer argument at idx from SafeFunc/ExposeFunc
// args without panicking on wrong types or non-finite numbers.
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
	default:
		return 0, false
	}
}

// ArgFloat safely extracts a finite float64 argument at idx from
// SafeFunc/ExposeFunc args without panicking on wrong types.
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
	default:
		return 0, false
	}
}

// ArgBool safely extracts a boolean argument at idx from SafeFunc/ExposeFunc
// args without panicking on wrong types.
func ArgBool(args []any, idx int) (bool, bool) {
	if idx < 0 || idx >= len(args) {
		return false, false
	}
	b, ok := args[idx].(bool)
	return b, ok
}
