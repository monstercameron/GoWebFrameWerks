//go:build js && wasm

package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// mountPreview mounts a drop zone and a file input that show the first image
// they receive through h.ImagePreview. The preview lives in an h.If branch, so
// the "clear" button disposes its owner and revokes the object URL.
func mountPreview() {
	_ = app.Mount("#app", previewScenario)
}

func previewScenario(context.Context) h.Node {
	file := rx.New[*h.EventFile](nil)
	shown := rx.New(false)
	take := func(ev h.Event) {
		files := ev.Files()
		if len(files) == 0 {
			return
		}
		file.Set(&files[0])
		shown.Set(true)
	}
	return h.Div(
		h.Div(
			h.TestID("drop-zone"),
			h.OnDragOver(func(h.Event) {}, h.Prevent()),
			h.OnDrop(take, h.Prevent()),
			h.T("drop an image"),
		),
		h.Input(h.TestID("file-input"), h.Type("file"), h.OnChange(take)),
		h.Button(h.TestID("clear"), h.OnClick(func(h.Event) { shown.Set(false) }), h.T("clear")),
		h.If(shown.Get, func(ctx context.Context) h.Node {
			return h.ImagePreview(file.Peek().PreviewURL(ctx), "dropped image", h.ImageItems(h.TestID("preview")))
		}),
	)
}
