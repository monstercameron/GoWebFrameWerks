//go:build !js || !wasm

package grpcws_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
)

func ExampleNewServer() {
	srv := grpcws.NewServer()
	grpcws.RegisterUnary(srv, "/echo.EchoService/Echo", grpcws.StringCodec{}, grpcws.StringCodec{},
		func(_ context.Context, req string) (string, error) {
			return "echo:" + req, nil
		},
	)

	ts := httptest.NewServer(srv)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")
	client, err := grpcws.Dial(context.Background(), wsURL)
	if err != nil {
		panic(err)
	}
	defer client.Close()

	reply, err := grpcws.Unary(context.Background(), client, "/echo.EchoService/Echo",
		"hello", grpcws.StringCodec{}, grpcws.StringCodec{})
	if err != nil {
		panic(err)
	}
	fmt.Println(reply)
	// Output:
	// echo:hello
}

func ExampleEncodeLPM() {
	frame, err := grpcws.EncodeLPM([]byte("payload"), false)
	if err != nil {
		panic(err)
	}

	payload, compressed, consumed, err := grpcws.DecodeLPM(frame, 1024)
	if err != nil {
		panic(err)
	}
	fmt.Printf("payload=%q compressed=%v consumed=%d\n", string(payload), compressed, consumed)
	// Output:
	// payload="payload" compressed=false consumed=12
}
