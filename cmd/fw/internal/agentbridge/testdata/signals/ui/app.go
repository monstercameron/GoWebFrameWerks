// Package ui is the page of the automatic signal name browser proof.
package ui

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// NewApp is the application both the server and the Wasm client mount.
func NewApp() *app.App {
	mux := router.New()
	mux.HandleIndex(HomePage)
	return app.New(mux)
}

type panel struct {
	zoom  *rx.Signal[int]
	title *rx.Signal[string]
}

// HomePage creates signals each way the dev tools name them, one in a loop and
// one in every list row. The marker comments locate the lines for the test.
func HomePage(context.Context, *router.Context) h.Node {
	menuOpen := rx.New(false) // define
	var p panel
	p.zoom = rx.New(1)                    // field
	q := panel{title: rx.New("t")}        // literal
	left, right := rx.New(10), rx.New(20) // pair
	named := rx.New(5).DevKey("named")

	for i := range 100 {
		scratch := rx.New(i) // loop
		_ = scratch
	}
	rows := rx.NewKeyedList([]string{"r1", "r2", "r3"}, func(s string) string { return s })

	return h.Main(
		h.P(h.ID("menu"), h.Text(func(t *rx.Track) string { return strconv.FormatBool(menuOpen.Get(t)) })),
		h.P(h.ID("zoom"), h.TextInt(p.zoom.Get)),
		h.P(h.ID("title"), h.Text(q.title.Get)),
		h.P(h.ID("pair"), h.TextInt(left.Get), h.T("/"), h.TextInt(right.Get)),
		h.P(h.ID("named"), h.TextInt(named.Get)),
		h.Button(h.ID("add"), h.Type("button"), h.Click(func() { rows.Append("r" + strconv.Itoa(rows.PeekLen()+1)) }), h.T("Add")),
		h.Ul(h.ID("rows"), h.For(rows, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			picked := rx.New(item.Peek()) // row
			return h.Li(h.Text(picked.Get))
		})),
	)
}
