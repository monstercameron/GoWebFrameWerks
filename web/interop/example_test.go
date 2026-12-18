package interop_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
)

func ExampleValidateScriptPolicy() {
	sameOrigin := interop.ValidateScriptPolicy(interop.ScriptPolicy{
		Src: "./chart_widget.js",
	})
	allowlisted := interop.ValidateScriptPolicy(interop.ScriptPolicy{
		Src:            "https://cdn.example.com/chart.min.js",
		AllowedOrigins: []string{"https://cdn.example.com"},
	})
	blocked := interop.ValidateScriptPolicy(interop.ScriptPolicy{
		Src: "javascript:alert(1)",
	})

	fmt.Println("same-origin ok:", sameOrigin == nil)
	fmt.Println("allowlisted https ok:", allowlisted == nil)
	fmt.Println("javascript blocked:", blocked != nil)
	// Output:
	// same-origin ok: true
	// allowlisted https ok: true
	// javascript blocked: true
}

func ExampleWidget() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	theme := rx.New("dark")

	node := interop.Widget(ctx, interop.WidgetConfig[string]{
		Name: "latency-chart",
		Tag:  "div",
		Script: &interop.ScriptPolicy{
			Src: "./chart_widget.js",
		},
		Props: theme.Get,
		Equal: func(a, b string) bool { return a == b },
		Attrs: []h.Item{
			h.TestID("latency-chart-host"),
		},
		Mount: func(_ context.Context, el *h.ElRef, initial string) (any, error) {
			bridge, ok := interop.JSGlobal("__FW_SCALE_CHART__")
			if !ok {
				return nil, nil
			}
			inst, _ := interop.Call(bridge, "mount", el)
			interop.Call(inst, "update", map[string]any{"theme": initial})
			return inst, nil
		},
		Update: func(inst any, next string) {
			interop.Call(inst, "update", map[string]any{"theme": next})
		},
		Unmount: func(inst any) {
			interop.Call(inst, "destroy")
		},
	})

	fmt.Println("widget node created:", node != nil)
	// Output:
	// widget node created: true
}
