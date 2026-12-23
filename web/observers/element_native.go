//go:build !js || !wasm

package observers

import (
	"fmt"
	"os"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// observable reports whether the browser could observe el, so that a test on
// native Go finds the value that a browser ignores. It accepts *h.ElRef, types
// that embed one, and the runtime's element handles. For any other value it
// writes a line to standard error. nil is refused without one: server renders
// pass it on purpose.
//
// A reference without an element is accepted. Elements do not exist in a server
// render, and the browser build waits for the mount.
func observable(name string, el any) bool {
	switch el.(type) {
	case interface{ Bind(view.ElementHandle) }, interface{ RawJS() (any, bool) }:
		return true
	case nil:
		return false
	}
	fmt.Fprintf(os.Stderr, "observers.%s: the browser cannot observe a %T; %s\n", name, el, elementHelp)
	return false
}
