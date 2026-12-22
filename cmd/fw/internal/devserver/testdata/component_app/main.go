//go:build js && wasm

// Command component_app is the page the component inspector browser test drives.
// Its rows are a keyed list that reverses in place, and each row is a named
// component that reads a signal and runs an effect, so the test can check reads,
// effects, causes and source lines end to end. The test finds source lines by the
// "mark:" comments.
package main

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type row struct {
	ID    int
	Label string
}

var ascending = []row{{ID: 1, Label: "alpha"}, {ID: 2, Label: "beta"}, {ID: 3, Label: "gamma"}}
var descending = []row{{ID: 3, Label: "gamma"}, {ID: 2, Label: "beta"}, {ID: 1, Label: "alpha"}}

var rows = rx.NewKeyedList(ascending, func(r row) int { return r.ID }) // mark:list
var flipped bool

// selected is read by every row and bumped by the Select button. Its dev key
// lets the inspector match the causal events it emits to the rows that read it.
var selected = rx.New(0).DevKey("selected") // mark:selected

// rowView is the component the test inspects by name and key.
func rowView(ctx context.Context, item rx.Read[row], _ rx.Read[int]) h.Node { // mark:rowView
	rx.DevName(ctx, "RowView")
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) { // mark:effect
		_ = item.Get(t)
	})
	return h.Li(h.Text(func(t *rx.Track) string {
		return item.Get(t).Label + " selected " + strconv.Itoa(selected.Get(t))
	}))
}

func reverse() {
	flipped = !flipped
	if flipped {
		rows.SetAll(descending)
		return
	}
	rows.SetAll(ascending)
}

func selectOne() {
	selected.Update(func(v int) int { return v + 1 })
}

func home(context.Context, *router.Context) h.Node {
	return h.Main(
		h.Button(h.ID("reverse"), h.Type("button"), h.Click(reverse), h.T("Reverse")),
		h.Button(h.ID("select"), h.Type("button"), h.Click(selectOne), h.T("Select")),
		h.Ul(h.ID("rows"), h.For(rows, rowView)),
	)
}

func main() {
	mux := router.New()
	mux.HandleIndex(home)
	a := app.New(mux)
	if err := a.Mount("#app"); err != nil {
		panic(err)
	}
}
