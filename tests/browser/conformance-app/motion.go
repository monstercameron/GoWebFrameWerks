//go:build js && wasm

package main

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// motionSection holds a Presence panel with a 240 ms Slide, so the browser
// test can switch reduced motion on while an entrance or an exit is running.
func motionSection(_ context.Context) h.Node {
	open := rx.New(false)
	return h.Section(
		h.TestID("sec-motion"),
		h.Button(h.TestID("motion-show"), h.T("Show Panel"), h.Click(func() { open.Set(true) })),
		h.Button(h.TestID("motion-hide"), h.T("Hide Panel"), h.Click(func() { open.Set(false) })),
		anim.Presence(open.Get,
			anim.Slide(anim.SlideUp, anim.WithDuration(240*time.Millisecond)),
			func(_ context.Context, phase rx.Read[anim.Phase]) h.Node {
				return h.Div(
					h.TestID("motion-panel"),
					h.BindAttr("data-phase", func(t *rx.Track) string { return phase.Get(t).String() }),
					h.T("Motion Panel"),
				)
			},
		),
	)
}
