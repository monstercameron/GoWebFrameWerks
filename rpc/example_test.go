//go:build !js || !wasm

package rpc_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

func ExampleQuery() {
	reg := rpc.NewRegistry()
	greet := rpc.Query[string, string](reg, "greeter.hello", rpc.AllowGET())
	rpc.Handle(reg, greet, func(_ context.Context, name string) (string, error) {
		return "Hello, " + name + "!", nil
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	ctx := rpc.WithSSRDispatch(context.Background(), reg, req)

	reply, err := greet.Call(ctx, "World")
	if err != nil {
		panic(err)
	}
	fmt.Println(reply)
	// Output:
	// Hello, World!
}

func ExampleAction() {
	type createReq struct {
		Title string `json:"title"`
	}
	type createResp struct {
		ID    int    `json:"id"`
		Title string `json:"title"`
	}

	reg := rpc.NewRegistry()
	create := rpc.Action[createReq, createResp](reg, "todos.create")
	rpc.Handle(reg, create, func(_ context.Context, in createReq) (createResp, error) {
		return createResp{ID: 1, Title: in.Title}, nil
	})

	srv := httptest.NewServer(reg.HTTPHandler())
	defer srv.Close()

	ctx := rpc.WithBaseURL(context.Background(), srv.URL)
	ctx = rpc.WithHTTPClient(ctx, srv.Client())

	resp, err := create.Call(ctx, createReq{Title: "Write docs"})
	if err != nil {
		panic(err)
	}
	fmt.Printf("%d: %s\n", resp.ID, resp.Title)
	// Output:
	// 1: Write docs
}

func ExampleWithMiddleware() {
	reg := rpc.NewRegistry()
	ping := rpc.Query[string, string](reg, "health.ping")
	rpc.Handle(reg, ping, func(_ context.Context, msg string) (string, error) {
		return "pong:" + msg, nil
	})

	rpc.WithMiddleware(reg, func(next rpc.HandlerFunc) rpc.HandlerFunc {
		return func(ctx context.Context, call *rpc.Call, in any) (any, error) {
			fmt.Println("middleware:", call.Name)
			return next(ctx, call, in)
		}
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	ctx := rpc.WithSSRDispatch(context.Background(), reg, req)

	out, err := ping.Call(ctx, "ok")
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
	// Output:
	// middleware: health.ping
	// pong:ok
}
