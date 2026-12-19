package router_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func ExampleNew() {
	mux := router.New()
	mux.HandleIndex(func(_ context.Context, _ *router.Context) h.Node {
		return h.H1(h.T("Home"))
	})
	mux.Handle("/users/{id}", func(_ context.Context, rc *router.Context) h.Node {
		return h.P(h.T("User: " + rc.PeekPathValue("id")))
	})

	res, err := mux.Resolve(context.Background(), "/users/42")
	if err != nil {
		panic(err)
	}
	fmt.Println(res.Status, res.Location.Pattern, res.Location.Params["id"])
	// Output:
	// 200 /users/{id} 42
}

func ExampleWriteHandoff() {
	store := router.NewMemoryHandoffStore()
	ctx := router.WithHandoffStore(context.Background(), store)

	_ = router.WriteHandoff(ctx, "fw:handoff:./scale/", map[string]string{
		"origin": "/benchmarks",
		"theme":  "dark",
	})

	data, ok := router.ConsumeHandoff(ctx, "fw:handoff:./scale/")
	_, stillPresent := router.ReadHandoff(ctx, "fw:handoff:./scale/")
	fmt.Println(ok, data["origin"], data["theme"], stillPresent)
	// Output:
	// true /benchmarks dark false
}

func ExampleLazyBinary() {
	store := router.NewMemoryHandoffStore()
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	ctx = router.WithHandoffStore(ctx, store)

	var target string
	mux := router.New()
	mux.Handle("/scale", router.LazyBinary(router.LazyBinaryConfig{
		EntryURL: "./scale/",
		WasmURL:  "./scale/scale.wasm",
		OnHandoff: func(_ context.Context, rc *router.Context) map[string]string {
			return map[string]string{
				"origin": rc.Path(rx.Untracked()),
				"theme":  "dark",
			}
		},
		Navigate: func(_ context.Context, url string) {
			target = url
		},
	}))

	res, err := mux.Resolve(ctx, "/scale")
	if err != nil {
		panic(err)
	}
	_, err = res.Render(ctx)
	if err != nil {
		panic(err)
	}

	handoff, ok := router.ConsumeHandoff(ctx, "fw:handoff:./scale/")
	fmt.Println(target, ok, handoff["origin"], handoff["theme"])
	// Output:
	// ./scale/ true /scale dark
}

func ExampleMux_Layout() {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	mux := router.New()
	mux.Layout(func(_ context.Context, _ *router.Context, outlet h.Node) h.Node {
		return h.Main(h.Attr("data-layout", "shell"), outlet)
	}, func(r *router.Mux) {
		r.Handle("/settings", func(_ context.Context, _ *router.Context) h.Node {
			return h.H1(h.T("Settings"))
		})
	})

	res, err := mux.Resolve(ctx, "/settings")
	if err != nil {
		panic(err)
	}
	node, err := res.Render(ctx)
	if err != nil {
		panic(err)
	}
	fmt.Println(node != nil, res.Status, res.Location.Pattern)
	// Output:
	// true 200 /settings
}
