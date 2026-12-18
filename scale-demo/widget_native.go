//go:build !js || !wasm

package main

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// renderChartWidget renders an SSR/native fallback summary matching the
// js/wasm Strict-CSP Canvas widget contract.
func renderChartWidget(_ context.Context, payload rx.Getter[ChartPayload]) h.Node {
	return h.Div(
		chartHostStyle,
		h.TestID("scale-chart-host"),
		h.Div(
			css.Style(
				css.Padding(css.Rem(1)),
				css.FontMono(),
				css.FontSizeXS(),
				css.Color(tokMuted),
			),
			h.BindText(func(t *rx.Track) string {
				p := payload(t)
				return "Canvas Widget SSR Fallback · theme=" + p.Theme +
					" · matched=" + strconv.FormatUint(uint64(p.Matched), 10) +
					" · p95=" + strconv.FormatUint(uint64(p.P95Us), 10) + "us"
			}),
		),
	)
}
