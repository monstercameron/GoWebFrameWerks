//go:build js && wasm

// Command client is the Wasm half of the measured-rows browser fixture. It
// hydrates the page and exposes its list to the test as window.page.
package main

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/app"
	measureapp "github.com/monstercameron/GoWebFrameWerks/tests/browser/measure-app"
)

func expose(p *measureapp.Page) {
	obj := js.Global().Get("Object").New()
	def := func(name string, fn func(args []int)) {
		obj.Set(name, js.FuncOf(func(_ js.Value, args []js.Value) any {
			ints := make([]int, len(args))
			for i, a := range args {
				ints[i] = a.Int()
			}
			fn(ints)
			return nil
		}))
	}
	messages := func(first, count int) []measureapp.Message {
		out := make([]measureapp.Message, count)
		for i := range out {
			out[i] = measureapp.NewMessage(first + i)
		}
		return out
	}
	def("prepend", func(a []int) { p.List.Prepend(messages(a[0], a[1])...) })
	def("append", func(a []int) { p.List.Append(messages(a[0], a[1])...) })
	def("remove", func(a []int) {
		kept := p.List.PeekAll()
		n := 0
		for _, m := range kept {
			if m.ID < a[0] || m.ID >= a[0]+a[1] {
				kept[n] = m
				n++
			}
		}
		p.List.SetAll(kept[:n])
	})
	def("move", func(a []int) { p.List.MoveKey(a[0], a[1]) })
	def("setWords", func(a []int) {
		p.List.UpdateKey(a[0], func(m *measureapp.Message) { m.Words = a[1] })
	})
	def("setWidth", func(a []int) { p.Width.Set(float64(a[0])) })
	def("show", func(a []int) { p.Show.Set(a[0] != 0) })
	def("toIndex", func(a []int) { p.Ctrl.ScrollToIndex(a[0]) })
	def("toEnd", func([]int) { p.Ctrl.ScrollToEnd() })
	js.Global().Set("page", obj)
}

func main() {
	js.Global().Set("__FW_FALLBACKS__", 0)
	fallbacks := 0
	a := measureapp.NewApp(expose, app.WithOnMount(func(context.Context) {
		js.Global().Set("__FW_MOUNTED__", true)
	}), app.WithOnError(func(_ context.Context, err error) {
		fallbacks++
		js.Global().Set("__FW_FALLBACKS__", fallbacks)
		js.Global().Get("console").Call("error", err.Error())
	}))
	if err := a.Mount("#app"); err != nil {
		js.Global().Get("console").Call("error", err.Error())
	}
}
