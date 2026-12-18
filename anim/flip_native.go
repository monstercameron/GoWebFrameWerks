//go:build !js || !wasm

package anim

import "github.com/monstercameron/GoWebFrameWerks/internal/view"

func applyPopLayout(el view.ElementHandle, rect view.Rect) {
	if pop, ok := el.(interface{ SetPopLayout(view.Rect) }); ok {
		pop.SetPopLayout(rect)
	}
}
