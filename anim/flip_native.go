//go:build !js || !wasm

package anim

import "github.com/monstercameron/GoWebFrameWerks/internal/view"

func applyPopLayout(el view.ElementHandle, rect view.Rect) {
	if pop, ok := el.(interface{ SetPopLayout(view.Rect) }); ok {
		pop.SetPopLayout(rect)
	}
}

// canPlay is always true off the browser, where animations are simulated and a
// test DOM runs mount hooks before it inserts the element.
func canPlay(view.ElementHandle) bool { return true }
