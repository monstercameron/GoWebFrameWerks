//go:build js && wasm

// Command matrix_app is the page the fw_matrix browser tests drive. It picks its
// locale from navigator.language, the way a client-side app does, and it has no
// Arabic text for "bye", so the text check must report that key in ar-EG cells
// only. Its notice is a named component that fw_matrix crops in every cell.
package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var bundle = newBundle()

// tag is the locale the page runs in.
var tag = js.Global().Get("navigator").Get("language").String()

func newBundle() *i18n.Bundle {
	b := i18n.NewBundle("en-US")
	b.AddMessages("en-US", map[string]string{"title": "Notice", "hello": "Hello", "bye": "Bye"})
	b.AddMessages("ar-EG", map[string]string{"title": "تنبيه", "hello": "مرحبا"})
	return b
}

// tr translates key in the page's locale. The bundle is bound on the context
// so i18n reports keys it cannot find in that locale.
func tr(key string) string {
	ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), tag), bundle)
	return i18n.T(ctx, key)
}

// shiftLater pushes the page down 240px in the Arabic locale only, 500ms after
// load: after the DOM has settled, so a check that stops at the first quiet
// moment would miss it.
func shiftLater() {
	if tag != "ar-EG" {
		return
	}
	var fn js.Func
	fn = js.FuncOf(func(js.Value, []js.Value) any {
		fn.Release()
		doc := js.Global().Get("document")
		banner := doc.Call("createElement", "div")
		banner.Set("id", "late-banner")
		banner.Get("style").Set("height", "240px")
		banner.Get("style").Set("background", "#eee")
		body := doc.Get("body")
		body.Call("insertBefore", banner, body.Get("firstChild"))
		return nil
	})
	js.Global().Call("setTimeout", fn, 500)
}

type notice struct{ ID int }

var notices = rx.NewKeyedList([]notice{{ID: 1}}, func(n notice) int { return n.ID })

// noticeView is the component fw_matrix crops by name.
func noticeView(ctx context.Context, _ rx.Read[notice], _ rx.Read[int]) h.Node {
	rx.DevName(ctx, "Notice")
	return h.Section(h.H1(h.T(tr("title"))), h.P(h.T(tr("hello"))), h.P(h.T(tr("bye"))))
}

func home(context.Context, *router.Context) h.Node {
	return h.Main(h.Ul(h.ID("notices"), h.For(notices, noticeView)))
}

func main() {
	shiftLater()
	mux := router.New()
	mux.HandleIndex(home)
	a := app.New(mux)
	if err := a.Mount("#app"); err != nil {
		panic(err)
	}
}
