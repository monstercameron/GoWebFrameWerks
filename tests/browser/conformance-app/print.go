//go:build js && wasm

package main

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// printScenario is a report page. Its button shows the paper version, prints
// it under its own title, and goes back to the screen version afterwards.
func printScenario(ctx context.Context) h.Node {
	paper := rx.New(false)
	status := rx.New("idle")
	return h.Div(
		head.Title("Reports"),
		h.IfElse(paper.Get,
			func(context.Context) h.Node {
				items := []h.Item{h.TestID("paper")}
				for i := 1; i <= 300; i++ {
					items = append(items, h.Li(h.T("Row "+strconv.Itoa(i))))
				}
				return h.Ul(items...)
			},
			func(context.Context) h.Node { return h.P(h.TestID("screen"), h.T("Summary")) },
		),
		h.Button(h.TestID("print"), h.Type("button"), h.T("Print"), h.OnClick(func(h.Event) {
			// A transition is still pending when Print is called.
			rx.Transition(ctx, func() { paper.Set(true) })
			status.Set("printing")
			app.Go(ctx, func(ctx context.Context) {
				err := device.PrintWithOptions(ctx, device.PrintOptions{Title: "Report 7"})
				paper.Set(false)
				if err != nil {
					status.Set("error: " + err.Error())
					return
				}
				status.Set("closed")
			})
		})),
		h.Span(h.TestID("status"), h.Text(status.Get)),
	)
}
