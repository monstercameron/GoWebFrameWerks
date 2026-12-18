//go:build !js || !wasm

package a11y

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

func rectFromElRef(ref *h.ElRef) Rect {
	if ref == nil {
		return Rect{}
	}
	r := ref.BoundingRect()
	return Rect{
		X:      r.Left,
		Y:      r.Top,
		Width:  r.Width,
		Height: r.Height,
	}
}

func platformPositionOverlay(_ context.Context, anchor, popup *h.ElRef, opts PositionOptions) *PositionedOverlay {
	initial := ComputeOverlayPosition(rectFromElRef(anchor), rectFromElRef(popup), Rect{}, opts)
	ov := newPositionedOverlay(anchor, popup, opts, initial)
	ov.updateFn = func() {}
	return ov
}
