//go:build js && wasm

package main

import (
	"context"
	"errors"
	"strconv"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// mountRetire mounts the build-retirement scenario: a page whose build (read
// from <meta name="fw-build">) keeps one grpcws socket open and enables the
// update prompt. The test server retires that build while the socket stays
// open, and the next call must end with a typed reload error and the banner.
func mountRetire() {
	_ = app.Mount("#app", retireScenario)
}

// retireLog appends one line to the sessionStorage log, which survives the
// update reload that the prompt triggers.
func retireLog(line string) {
	ss := js.Global().Get("sessionStorage")
	prev := ss.Call("getItem", "retire-log")
	if prev.Type() == js.TypeString && prev.String() != "" {
		line = prev.String() + ";" + line
	}
	ss.Call("setItem", "retire-log", line)
}

func retireScenario(ctx context.Context) h.Node {
	ss := js.Global().Get("sessionStorage")
	loads := 1
	if v := ss.Call("getItem", "retire-loads"); v.Type() == js.TypeString {
		loads, _ = strconv.Atoi(v.String())
		loads++
	}
	ss.Call("setItem", "retire-loads", strconv.Itoa(loads))

	status := rx.New("connecting")
	draft := "typed-draft"
	app.EnableUpdatePrompt(ctx, "", app.UpdatePromptOptions{
		SaveState: func() map[string]string { return map[string]string{"draft": draft} },
		OnUpdate: func(info app.BuildUpdateInfo) bool {
			retireLog("update|" + info.ClientBuild + ">" + info.ServerBuild)
			return true
		},
	})

	var client *grpcws.Client
	app.Go(ctx, func(ctx context.Context) {
		loc := js.Global().Get("location")
		c, err := grpcws.Dial(ctx, "ws://"+loc.Get("host").String()+"/_fw/grpc-ws")
		if err != nil {
			status.Set("dial-error")
			return
		}
		client = c
		status.Set("connected")
	})

	call := func(method string) {
		app.Go(ctx, func(ctx context.Context) {
			got, err := grpcws.Unary(ctx, client, method, "x", grpcws.StringCodec{}, grpcws.StringCodec{})
			var rr *grpcws.ReloadRequiredError
			switch {
			case err == nil:
				retireLog("ok|" + got)
			case errors.As(err, &rr):
				retireLog("reload|" + rr.ClientBuild + ">" + rr.ServerBuild)
			default:
				st, _ := grpcws.FromError(err)
				retireLog("status|" + strconv.Itoa(int(st.Code)))
			}
		})
	}
	return h.Div(
		h.Span(h.TestID("retire-status"), h.Text(func(t *rx.Track) string { return status.Get(t) })),
		h.Button(h.TestID("retire-write"), h.T("Write"), h.Click(func() { call("/t.S/Write") })),
		h.Button(h.TestID("retire-fail"), h.T("Fail"), h.Click(func() { call("/t.S/Fail") })),
	)
}
