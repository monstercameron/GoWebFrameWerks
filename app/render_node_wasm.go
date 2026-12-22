//go:build js && wasm

package app

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// RenderNodeSSR renders a view.Node tree to HTML while collecting CSS rules into
// sink, <head> directives into hc, and PortalNode output into portalSlots.
//
// The js/wasm build has no server renderer. This stub keeps the signature of the
// native function, so a package that also builds for Wasm still compiles. The
// signature returns a string and cannot carry an error, so a call panics with
// FW-APP-INVALID-CONFIG. Call RenderNodeSSR only from a file with the constraint
// //go:build !js || !wasm.
func RenderNodeSSR(
	ctx context.Context,
	node h.Node,
	sink *css.Sink,
	hc *head.Collector,
	portalSlots map[string]*strings.Builder,
) string {
	panic(errcode.New(errcode.AppInvalidConfig, "app: RenderNodeSSR is native-only and cannot run in a js/wasm build", nil))
}
