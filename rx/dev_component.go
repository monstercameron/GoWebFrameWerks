package rx

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// DevName names the component whose Owner ctx carries, for the component
// inspector (fw_component_tree, fw_component, fw_highlight) when built with
// -tags fwdev. It also records the line DevName was called from as the
// component's source location.
//
// The framework already names a component by the function it calls (the root
// function, a router page, an h.For row function, an h.If branch function), but
// an anonymous closure shows up as "pkg.Func.func1". Call DevName at the top of
// the component function to give it the name an agent will look for:
//
//	func CartRow(ctx context.Context, item rx.Read[Item]) h.Node {
//		rx.DevName(ctx, "CartRow")
//		...
//	}
//
// In default and production builds DevName compiles to nothing.
func DevName(ctx context.Context, name string) {
	if !devhook.Enabled || name == "" {
		return
	}
	devNameAt(ctx, name, 1)
}
