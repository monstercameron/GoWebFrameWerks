//go:build js && wasm

// Command netfault_app is the page the network fault tests drive: each button
// runs one rpc, stream or socket path of the framework and logs the outcome.
package main

import (
	"context"
	"errors"
	"strconv"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
)

type message struct {
	Message string `json:"message"`
}

type tickRequest struct {
	From int `json:"from"`
}

type tick struct {
	Value int `json:"value"`
}

var (
	registry = rpc.NewRegistry()
	flaky    = rpc.Query[message, message](registry, "flaky", rpc.WithRetry(3, 10*time.Millisecond))
	save     = rpc.Action[message, message](registry, "save")
	ping     = rpc.Query[message, message](registry, "ping")
	slow     = rpc.Query[message, message](registry, "slow")
	ticks    = rpc.Stream[tickRequest, tick](registry, "ticks")
	// cached is served stale-while-revalidate: a second call answers from
	// the cache at once and refreshes it in the background.
	cached = rpc.Query[message, message](registry, "cached", rpc.WithSWR(0, time.Minute))
	// packed answers with the codec's binary form instead of JSON.
	packed = rpc.Query[string, string](registry, "packed", rpc.WithCodec(textCodec))
)

// textCodec is a typed binary codec for strings, the kind of codec a fault
// body must be encoded with.
var textCodec = rpc.NewRecordWireCodec(
	func(w *rpc.WireWriter, s string) { w.WriteString(s) },
	func(r *rpc.WireReader) (string, error) { return r.ReadString() },
)

func log(s string) { println("APP " + s) }

func describe(err error) string {
	var se *rpc.StatusError
	if errors.As(err, &se) {
		return "status=" + strconv.Itoa(se.Status) + " code=" + se.Code + " message=" + se.Message + " field=" + se.Fields["name"]
	}
	return "network"
}

func report(name string, reply message, err error) {
	if err != nil {
		log(name + " failed " + describe(err))
		return
	}
	log(name + " ok " + reply.Message)
}

func button(id string, onClick func()) {
	doc := js.Global().Get("document")
	b := doc.Call("createElement", "button")
	b.Set("id", id)
	b.Set("textContent", id)
	b.Call("addEventListener", "click", js.FuncOf(func(js.Value, []js.Value) any {
		go onClick()
		return nil
	}))
	doc.Get("body").Call("appendChild", b)
}

// paragraph appends an empty paragraph with id and returns it.
func paragraph(id string) js.Value {
	doc := js.Global().Get("document")
	p := doc.Call("createElement", "p")
	p.Set("id", id)
	doc.Get("body").Call("appendChild", p)
	return p
}

func on(event string, fn func()) {
	js.Global().Call("addEventListener", event, js.FuncOf(func(js.Value, []js.Value) any {
		fn()
		return nil
	}))
}

func main() {
	ctx := context.Background()
	// The query cache makes the cached procedure stale-while-revalidate.
	cacheCtx := rpc.WithQueryCache(ctx)
	wsURL := "ws://" + js.Global().Get("location").Get("host").String()

	button("flaky", func() {
		reply, err := flaky.Call(ctx, message{Message: "a"})
		report("flaky", reply, err)
	})
	button("save", func() {
		reply, err := save.Call(ctx, message{Message: "b"})
		report("save", reply, err)
	})
	// The form submits save and shows its error in #form-error, so a test can
	// check the page text, not only the log.
	formCtx, _ := rx.NewRootContext(ctx)
	form := validate.NewTypedForm(formCtx, message{Message: "form"})
	formError := paragraph("form-error")
	rx.Effect(formCtx, func(_ context.Context, t *rx.Track) {
		formError.Set("textContent", form.SubmitError(t))
	})
	button("form", form.Submit(formCtx, func(c context.Context, m message) error {
		_, err := save.Call(c, m)
		return err
	}))

	var cursor int
	var cancel func()
	subscribe := func() {
		cancel = ticks.Subscribe(ctx, tickRequest{From: cursor}, func(t tick) {
			cursor = t.Value
			log("tick " + strconv.Itoa(t.Value))
		}, func(err error) { log("tick stream error: " + err.Error()) })
	}
	button("stream", subscribe)
	on("offline", func() {
		if cancel != nil {
			cancel()
		}
		log("offline onLine=" + strconv.FormatBool(js.Global().Get("navigator").Get("onLine").Bool()))
	})
	on("online", func() {
		log("online cursor=" + strconv.Itoa(cursor))
		if cancel != nil {
			go subscribe()
		}
	})

	app.EnableUpdatePrompt(ctx, "build-1", app.UpdatePromptOptions{})
	button("retire", func() {
		for range 2 {
			go func() {
				reply, err := ping.Call(ctx, message{Message: "c"})
				report("ping", reply, err)
			}()
		}
	})

	var owner *rx.Owner
	button("hang", func() {
		var owned context.Context
		owned, owner = rx.NewRootContext(ctx)
		rx.NewResource(owned, func(c context.Context) (message, error) {
			log("slow started")
			reply, err := slow.Call(c, message{Message: "d"})
			log("slow ended canceled=" + strconv.FormatBool(c.Err() != nil))
			return reply, err
		})
	})
	button("dispose", func() {
		owner.Dispose()
		log("owner disposed")
	})

	button("cached", func() {
		reply, err := cached.Call(cacheCtx, message{Message: "c"})
		report("cached", reply, err)
	})
	button("packed", func() {
		reply, err := packed.Call(ctx, "ask")
		if err != nil {
			log("packed failed " + describe(err))
			return
		}
		log("packed ok " + reply)
	})

	var live *realtime.WebSocketClient
	button("live", func() {
		if live != nil {
			return
		}
		c, err := realtime.DialWebSocket(ctx, wsURL+"/realtime", realtime.WebSocketOptions{
			InitialBackoff: 10 * time.Millisecond,
			MaxBackoff:     50 * time.Millisecond,
		})
		if err != nil {
			log("live dial failed")
			return
		}
		live = c
		c.OnStateChange(func(st realtime.ConnState) { log("live state " + st.String()) })
		c.OnMessage(func(b []byte) { log("live echo " + string(b)) })
	})
	button("livesend", func() {
		if live != nil {
			_ = live.SendText(ctx, "ping")
		}
	})

	var client *grpcws.Client
	button("grpc", func() {
		if client == nil {
			c, err := grpcws.Dial(ctx, wsURL+"/grpc", grpcws.WithReconnect(10*time.Millisecond, 50*time.Millisecond, 0))
			if err != nil {
				log("grpc dial failed")
				return
			}
			client = c
		}
		reply, err := grpcws.Unary[string, string](ctx, client, "/chat.Echo/Say",
			`{"text":"hello","password":"WSSECRET1"}`, grpcws.StringCodec{}, grpcws.StringCodec{})
		if err != nil {
			log("grpc failed")
			return
		}
		log("grpc ok " + strconv.Itoa(len(reply)))
	})

	button("socket", func() {
		ws := js.Global().Get("WebSocket").New(wsURL + "/realtime")
		ws.Set("onopen", js.FuncOf(func(js.Value, []js.Value) any {
			ws.Call("send", `{"text":"realtime hello","token":"WSSECRET2"}`)
			return nil
		}))
		ws.Set("onmessage", js.FuncOf(func(js.Value, []js.Value) any {
			log("socket message")
			return nil
		}))
		ws.Set("onclose", js.FuncOf(func(_ js.Value, args []js.Value) any {
			log("socket closed code=" + strconv.Itoa(args[0].Get("code").Int()))
			return nil
		}))
	})

	log("ready")
	select {}
}
