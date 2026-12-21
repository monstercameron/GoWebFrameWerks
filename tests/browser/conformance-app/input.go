//go:build js && wasm

package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// mountInput mounts a text field that records the data, inputType and
// isComposing of every beforeinput event, and a button that writes to the
// clipboard through the portable device helper.
func mountInput() {
	_ = app.Mount("#app", inputScenario)
}

func inputScenario(ctx context.Context) h.Node {
	log := rx.New("")
	status := rx.New("idle")
	return h.Div(
		h.Input(
			h.TestID("field"), h.Type("text"),
			h.OnBeforeInput(func(e h.Event) {
				composing := "0"
				if e.IsComposing() {
					composing = "1"
				}
				log.Update(func(s string) string {
					return s + e.InputData() + "|" + e.InputType() + "|" + composing + ";"
				})
			}, h.AllowDefault()),
		),
		h.Span(h.TestID("log"), h.Text(log.Get)),
		h.Button(h.TestID("copy"), h.Type("button"), h.T("Copy"),
			h.OnClick(func(h.Event) {
				device.ClipboardWriteTextAsync(ctx, "bill total 42", func(err error) {
					if err != nil {
						status.Set("error: " + err.Error())
						return
					}
					status.Set("copied")
				})
			}),
		),
		h.Span(h.TestID("status"), h.Text(status.Get)),
	)
}
