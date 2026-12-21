package router

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devcomp"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// devPage registers each render of page, mounted for route, as a component named
// after the application's page function. Outside -tags fwdev it returns page unchanged.
func devPage(route string, page PageFunc) PageFunc {
	if !devhook.Enabled || page == nil {
		return page
	}
	f := devcomp.NewPage("page", route, page)
	return func(ctx context.Context, rc *Context) h.Node {
		id := devcomp.Enter(ctx, f, "", false)
		return devcomp.Exit(id, page(ctx, rc))
	}
}

// devLayout registers each render of layout as a component named after the
// application's layout function. Outside -tags fwdev it returns layout unchanged.
func devLayout(layout LayoutFunc) LayoutFunc {
	if !devhook.Enabled || layout == nil {
		return layout
	}
	f := devcomp.New("layout", layout)
	return func(ctx context.Context, rc *Context, outlet h.Node) h.Node {
		id := devcomp.Enter(ctx, f, "", false)
		return devcomp.Exit(id, layout(ctx, rc, outlet))
	}
}
