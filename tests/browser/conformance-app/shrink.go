//go:build js && wasm

package main

import (
	"context"
	"errors"
	"strconv"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// mountShrink mounts a file input that shrinks the chosen picture with the
// options in window.__shrink ({edge, type, quality}) and previews the result,
// unless noPreview is set.
// The "cancel" button cancels the running call.
func mountShrink() {
	_ = app.Mount("#app", shrinkScenario)
}

type shrunk struct {
	file device.File
	text string
}

func shrinkScenario(ctx context.Context) h.Node {
	res := rx.New[*shrunk](nil)
	var cancel context.CancelFunc = func() {}
	take := func(files []device.File) {
		in := files[0]
		cfg := js.Global().Get("__shrink")
		o := device.ShrinkOptions{MaxEdge: cfg.Get("edge").Int()}
		if v := cfg.Get("type"); v.Truthy() {
			o.Type = v.String()
		}
		if v := cfg.Get("quality"); v.Truthy() {
			o.Quality = v.Float()
		}
		app.Go(ctx, func(bg context.Context) {
			var callCtx context.Context
			callCtx, cancel = context.WithCancel(bg)
			defer cancel()
			out, err := in.Shrink(callCtx, o)
			res.Set(&shrunk{file: out, text: describeShrink(in, out, err)})
		})
	}
	return h.Div(
		h.Input(h.TestID("file-input"), h.Type("file"), device.BindFiles(take)),
		h.Button(h.TestID("cancel"), h.T("cancel"), h.Click(func() { cancel() })),
		h.If(func(t *rx.Track) bool { return res.Get(t) != nil }, func(ctx context.Context) h.Node {
			r := res.Peek()
			if js.Global().Get("__shrink").Get("noPreview").Truthy() {
				return h.Span(h.TestID("result"), h.T(r.text))
			}
			return h.Div(
				h.Span(h.TestID("result"), h.T(r.text)),
				h.ImagePreview(r.file.PreviewURL(ctx), "smaller picture", h.ImageItems(h.TestID("preview"))),
			)
		}),
	)
}

// describeShrink is "name|type|size|same" or the kind of error.
func describeShrink(in, out device.File, err error) string {
	switch {
	case errors.Is(err, device.ErrUnsupportedType):
		return "unsupported"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case err != nil:
		return "error: " + err.Error()
	}
	a, _ := in.JSBlob()
	b, _ := out.JSBlob()
	same := a.(js.Value).Equal(b.(js.Value))
	return out.Name + "|" + out.Type + "|" + strconv.FormatInt(out.Size, 10) + "|" + strconv.FormatBool(same)
}
