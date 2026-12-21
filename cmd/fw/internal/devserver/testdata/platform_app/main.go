//go:build js && wasm

// Command platform_app is the page the worker, storage, permission and passkey
// tests drive. Each function on the fx global runs one framework path and
// resolves to a short outcome.
package main

import (
	"context"
	"errors"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/auth"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

type message struct {
	Message string `json:"message"`
}

var (
	procedures = rpc.NewRegistry()
	profile    = rpc.Query[message, message](procedures, "profile", rpc.WithStaleTime(time.Hour))

	tasks = parallel.NewRegistry()
	hello = parallel.Define(tasks, "hello", func(_ context.Context, in string) (string, error) {
		println("WORKER says " + in)
		return "hello " + in, nil
	})
	boom = parallel.Define(tasks, "boom", func(ctx context.Context, _ string) (string, error) {
		// A goroutine panic is not recovered by the pool: it ends the worker.
		go func() { panic("WORKER boom") }()
		<-ctx.Done()
		return "", ctx.Err()
	})
)

func export(fx js.Value, name string, fn func() (string, error)) {
	fx.Set(name, js.FuncOf(func(js.Value, []js.Value) any {
		var executor js.Func
		executor = js.FuncOf(func(_ js.Value, args []js.Value) any {
			resolve := args[0]
			go func() {
				defer executor.Release()
				out, err := fn()
				if err != nil {
					out = "error " + err.Error()
				}
				resolve.Invoke(out)
			}()
			return nil
		})
		return js.Global().Get("Promise").New(executor)
	}))
}

func main() {
	pool := parallel.NewPool(tasks, parallel.WithMaxWorkers(1))
	if js.Global().Get("window").IsUndefined() {
		if err := pool.ServeWorker(context.Background()); err != nil {
			println(err.Error())
		}
		return
	}
	ctx := rpc.WithQueryCache(context.Background())
	rpc.EnableCrossTabInvalidation(ctx, nil, "fx")
	work := pool.BindRuntime(context.Background())
	fx := js.Global().Get("Object").New()

	export(fx, "profile", func() (string, error) {
		reply, err := profile.Call(ctx, message{Message: "me"})
		return reply.Message, err
	})
	export(fx, "invalidate", func() (string, error) {
		return "sent", rpc.InvalidateAcrossTabs(ctx, nil, nil, "profile")
	})
	export(fx, "hello", func() (string, error) { return hello.Run(work, "tools") })
	export(fx, "boom", func() (string, error) {
		bounded, cancel := context.WithTimeout(work, 5*time.Second)
		defer cancel()
		_, err := boom.Run(bounded, "")
		if err != nil {
			return "failed", nil
		}
		return "no failure", nil
	})
	export(fx, "pwa", func() (string, error) {
		if _, err := pwa.Register(context.Background(), "/sw.js"); err != nil {
			return "", err
		}
		return "registered", nil
	})
	export(fx, "register", func() (string, error) {
		_, err := auth.CreatePasskey(context.Background(), auth.PasskeyCreateOptions{
			RP:               auth.PasskeyRP{Name: "fx"},
			User:             auth.PasskeyUser{ID: []byte("user-1"), Name: "ada", DisplayName: "Ada"},
			Challenge:        []byte("0123456789abcdef0123456789abcdef"),
			ResidentKey:      "required",
			UserVerification: "required",
			TimeoutMS:        5000,
		})
		return outcome(err), nil
	})
	export(fx, "login", func() (string, error) {
		_, err := auth.RequestPasskey(context.Background(), auth.PasskeyRequestOptions{
			Challenge:        []byte("fedcba9876543210fedcba9876543210"),
			UserVerification: "required",
			TimeoutMS:        5000,
		})
		return outcome(err), nil
	})
	export(fx, "clipboard", func() (string, error) {
		_, err := device.ClipboardReadText(context.Background())
		if errors.Is(err, device.ErrPermissionDenied) {
			return "denied", nil
		}
		return outcome(err), nil
	})

	js.Global().Set("fx", fx)
	println("APP ready")
	select {}
}

func outcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, auth.ErrPasskeyCancelled):
		return "passkey cancelled"
	default:
		return "error " + err.Error()
	}
}
