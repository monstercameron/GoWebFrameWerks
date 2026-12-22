//go:build !js || !wasm

package app

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// FragmentResult contains standalone fragment HTML and the CSS collected while
// rendering it. A fresh reactive root is used for every call, so identities and
// cleanup are scoped to that fragment render.
type FragmentResult struct {
	HTML string
	CSS  string
}

// RenderFragment renders a server-owned node without document, boot, persistence,
// or hydration state. The context controls the render lifetime. Document-only
// head directives are unsupported because a fragment has no document head.
func (a *App) RenderFragment(ctx context.Context, node h.Node) (FragmentResult, error) {
	if a == nil {
		return FragmentResult{}, errcode.New(errcode.ConcPanic, "app is nil", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return FragmentResult{}, err
	}
	ctx, owner := rx.NewRootContext(ctx)
	defer owner.Dispose()
	// With the external sheet on, the page already links the global rules, so a
	// fragment carries only its own CSS.
	var globals []css.GlobalRule
	if a.externalCSS() == nil {
		globals = a.globalCSS
	}
	sink := css.NewSink(globals...)
	renderer := newSSRRenderer(a, sink, nil, make(map[string]*strings.Builder), false)
	renderer.rejectDocumentNodes = true
	var b strings.Builder
	renderer.renderNode(ctx, &b, node)
	if err := ctx.Err(); err != nil {
		return FragmentResult{}, err
	}
	if renderer.chunkErr != nil {
		return FragmentResult{}, renderer.chunkErr
	}
	return FragmentResult{HTML: b.String(), CSS: sink.Render()}, nil
}
