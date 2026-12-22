//go:build js && wasm

// Command notify_app is the page that the notification press test drives. The
// fx global registers the service worker and shows a notification.
package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

// export sets fx[name] to a function of one string that resolves to "ok" or to
// the error text.
func export(fx js.Value, name string, fn func(arg string) error) {
	fx.Set(name, js.FuncOf(func(_ js.Value, args []js.Value) any {
		arg := ""
		if len(args) > 0 {
			arg = args[0].String()
		}
		var executor js.Func
		executor = js.FuncOf(func(_ js.Value, args []js.Value) any {
			resolve := args[0]
			go func() {
				defer executor.Release()
				if err := fn(arg); err != nil {
					resolve.Invoke(err.Error())
					return
				}
				resolve.Invoke("ok")
			}()
			return nil
		})
		return js.Global().Get("Promise").New(executor)
	}))
}

func main() {
	mux := router.New()
	page := func(name string) router.PageFunc {
		return func(context.Context, *router.Context) h.Node { return h.H1(h.ID("page"), h.T(name)) }
	}
	mux.HandleIndex(page("start"))
	mux.Handle("/home", page("home"))
	mux.Handle("/notifications", page("notifications"))

	fx := js.Global().Get("Object").New()
	export(fx, "register", func(string) error {
		_, err := pwa.Register(context.Background(), "/sw.js")
		return err
	})
	show := func(url string, onClick func()) error {
		_, err := device.ShowNotificationWithOptions(context.Background(), device.NotificationOptions{
			Title: "Reminder", URL: url, Data: "d", OnClick: onClick,
		})
		return err
	}
	export(fx, "show", func(url string) error { return show(url, nil) })
	export(fx, "showWithCallback", func(url string) error {
		return show(url, func() { js.Global().Set("clicked", true) })
	})
	js.Global().Set("fx", fx)
	// Mount returns only when the app ends.
	if err := app.New(mux).Mount("#app"); err != nil {
		println(err.Error())
	}
}
