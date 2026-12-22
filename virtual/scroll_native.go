//go:build !js || !wasm

package virtual

import "github.com/monstercameron/GoWebFrameWerks/h"

func observeTarget(el *h.ElRef) any {
	if el == nil {
		return nil
	}
	return el
}

func readScrollTop(ev h.Event, _ *h.ElRef) float64 {
	return ev.ScrollTop()
}

func readClientHeight(_ *h.ElRef) float64 {
	return 0
}

func writeScrollTop(_ *h.ElRef, _ float64) {}

// rowsInUse reports no rows off the browser, which has no focus or selection.
func rowsInUse(_ *h.ElRef) func(row *h.ElRef) bool { return nil }

// newFrames runs fn at once: nothing is painted off the browser.
func newFrames() (next func(fn func()), stop func()) {
	return func(fn func()) { fn() }, func() {}
}
