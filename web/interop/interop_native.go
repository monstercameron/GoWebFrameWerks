//go:build !js || !wasm

package interop

import "context"

// IsBrowser reports whether code is executing inside a browser DOM environment.
// On native/SSR builds it always returns false.
func IsBrowser() bool {
	return false
}

// JSGlobal looks up a named global object. On native builds it returns values
// registered via SetMockGlobal.
func JSGlobal(name string) (any, bool) {
	return lookupMockGlobal(name)
}

// Call invokes method on target with args. On native builds target may implement
// Callable or be map[string]func(args ...any) any.
func Call(target any, method string, args ...any) (any, bool) {
	return callMockTarget(target, method, args...)
}

func shouldLoadScriptSync(_ context.Context, _ ScriptPolicy) bool {
	return true
}

func loadScriptPlatform(_ context.Context, _ ScriptPolicy) error {
	return nil
}
