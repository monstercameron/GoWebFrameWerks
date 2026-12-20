//go:build !js || !wasm

package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

func animHandle(el view.ElementHandle) view.ElementHandle { return el }

// observeSeen is the native stand-in: there is no viewport, so nothing is seen.
func observeSeen(ctx context.Context, _ *h.ElRef) rx.Getter[observers.IntersectionEntry] {
	return observers.ObserveIntersection(ctx, nil, revealOpts)
}
