//go:build js && wasm

// Command client is the Wasm grpc-ws.v1 client used by the previous-release
// compatibility test. It runs once in a JavaScript host with a WebSocket and
// reports one JSON object through __fwCompatDone. It needs only API that
// exists in both the current tree and the previous release tag.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
)

const (
	echoPath  = "/compat.Service/Echo"
	ticksPath = "/compat.Service/Ticks"
	holdPath  = "/compat.Service/Hold"
)

type result struct {
	Echo              string   `json:"echo"`
	TicksFirst        string   `json:"ticksFirst"`
	CancelRecvError   string   `json:"cancelRecvError"`
	HoldFirst         string   `json:"holdFirst"`
	HoldDone          string   `json:"holdDone"`
	HoldEnd           string   `json:"holdEnd"`
	RefusedAfterDrain bool     `json:"refusedAfterDrain"`
	Failures          []string `json:"failures"`
}

func main() {
	url := js.Global().Get("__fwCompatURL").String()
	out, err := json.Marshal(run(url))
	if err != nil {
		out = []byte(`{"failures":["marshal"]}`)
	}
	js.Global().Call("__fwCompatDone", string(out))
	select {}
}

func run(url string) result {
	var r result
	fail := func(step string, err error) {
		r.Failures = append(r.Failures, step+": "+err.Error())
	}
	ctx := context.Background()
	c, err := grpcws.Dial(ctx, url)
	if err != nil {
		fail("dial", err)
		return r
	}
	defer c.Close()

	echo, err := grpcws.Unary(ctx, c, echoPath, "hello", grpcws.StringCodec{}, grpcws.StringCodec{})
	if err != nil {
		fail("echo", err)
	}
	r.Echo = echo

	// Cancellation: the server reports ready, the client resets the stream by
	// cancelling its context, and the server handler must observe that cancel.
	cctx, cancel := context.WithCancel(ctx)
	ticks, err := grpcws.OpenServerStream(cctx, c, ticksPath, "go", grpcws.StringCodec{}, grpcws.StringCodec{})
	if err != nil {
		fail("open ticks", err)
	} else {
		first, err := ticks.Recv()
		if err != nil {
			fail("ticks first", err)
		}
		r.TicksFirst = first
		cancel()
		_, err = ticks.Recv()
		r.CancelRecvError = errText(err)
		_ = ticks.Close()
	}
	cancel()

	// Drain: the server holds this call open until the drain has begun. The
	// call must finish normally, then a new connection must be refused.
	hold, err := grpcws.OpenServerStream(ctx, c, holdPath, "go", grpcws.StringCodec{}, grpcws.StringCodec{})
	if err != nil {
		fail("open hold", err)
	} else {
		first, err := hold.Recv()
		if err != nil {
			fail("hold first", err)
		}
		r.HoldFirst = first
		done, err := hold.Recv()
		if err != nil {
			fail("hold done", err)
		}
		r.HoldDone = done
		_, err = hold.Recv()
		r.HoldEnd = errText(err)
		if err != nil && !errors.Is(err, io.EOF) {
			fail("hold end", err)
		}
		_ = hold.Close()
	}
	if c2, err := grpcws.Dial(ctx, url); err != nil {
		r.RefusedAfterDrain = true
	} else {
		_ = c2.Close()
	}
	return r
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
