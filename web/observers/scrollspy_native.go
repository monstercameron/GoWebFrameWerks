//go:build !js || !wasm

package observers

import "context"

// ScrollSpy reports which section is in view as the page scrolls. Native hosts
// have no layout or scroll position, so ScrollSpy never calls fn and returns a
// no-op stop function. Tests that need a section change call fn directly.
func ScrollSpy(_ context.Context, _ []string, _ func(id string)) func() {
	return func() {}
}
