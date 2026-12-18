//go:build js && wasm

package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// renderChartWidget wraps the Strict-CSP external vanilla JS Canvas widget
// (window.__FW_SCALE_CHART__) using h.OnMount + rx.WatchSync + rx.OnCleanup.
func renderChartWidget(_ context.Context, payload rx.Getter[ChartPayload]) h.Node {
	return h.Div(
		chartHostStyle,
		h.TestID("scale-chart-host"),
		h.OnMount(func(mountCtx context.Context, el *h.ElRef) {
			jsEl, ok := el.JS()
			if !ok {
				return
			}
			bridge := js.Global().Get("__FW_SCALE_CHART__")
			if bridge.IsUndefined() || bridge.IsNull() {
				return
			}
			mountFn := bridge.Get("mount")
			if mountFn.Type() != js.TypeFunction {
				return
			}
			handle := bridge.Call("mount", jsEl)
			if handle.IsUndefined() || handle.IsNull() {
				return
			}

			arrayCtor := js.Global().Get("Array")
			objCtor := js.Global().Get("Object")

			rx.WatchSync(mountCtx, func(t *rx.Track) {
				p := payload(t)
				buckets := arrayCtor.New(len(p.Buckets))
				for i, v := range p.Buckets {
					buckets.SetIndex(i, v)
				}
				frames := arrayCtor.New(len(p.FrameDeltas))
				for i, v := range p.FrameDeltas {
					frames.SetIndex(i, v)
				}

				dataObj := objCtor.New()
				dataObj.Set("theme", p.Theme)
				dataObj.Set("buckets", buckets)
				dataObj.Set("p95Us", p.P95Us)
				dataObj.Set("avgUs", p.AvgUs)
				dataObj.Set("maxUs", p.MaxUs)
				dataObj.Set("matched", p.Matched)
				dataObj.Set("frameDeltas", frames)
				dataObj.Set("fps", p.FPS)

				handle.Call("update", dataObj)
			})

			rx.OnCleanup(mountCtx, func() {
				if destroyFn := handle.Get("destroy"); destroyFn.Type() == js.TypeFunction {
					handle.Call("destroy")
				}
			})
		}),
	)
}
