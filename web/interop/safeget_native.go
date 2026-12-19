//go:build !js || !wasm

package interop

type interopError string

func (e interopError) Error() string { return string(e) }

// ErrUnavailable indicates that a browser JavaScript runtime or target object
// is unavailable for guarded property access.
var ErrUnavailable error = interopError("interop: browser JS runtime is unavailable")

// SafeGet reads target[prop] in browser WebAssembly runtimes. On native/SSR
// builds it always returns (nil, ErrUnavailable).
func SafeGet(target any, prop string) (any, error) {
	return nil, ErrUnavailable
}

// SafeSet writes target[prop] = value in browser WebAssembly runtimes. On
// native/SSR builds it always returns ErrUnavailable.
func SafeSet(target any, prop string, value any) error {
	return ErrUnavailable
}
