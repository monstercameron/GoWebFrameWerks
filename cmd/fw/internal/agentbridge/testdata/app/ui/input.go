package ui

import (
	"context"
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// dragRow keeps a pointer drag on a row from selecting text or scrolling.
var dragRow = css.Style(css.Decls("height: 30px; touch-action: none; user-select: none"))

// InputPage holds what the trusted-drive test types into and drags: an input
// whose beforeinput handler rejects digits, and a list, animated with
// anim.ForFLIP, that a pointer drag reorders.
func InputPage(context.Context, *router.Context) h.Node {
	letters := rx.New("").DevKey("letters")
	order := rx.New("A,B,C").DevKey("order")
	rows := rx.NewKeyedList([]string{"A", "B", "C"}, func(s string) string { return s })
	refs := map[string]*h.ElRef{"A": {}, "B": {}, "C": {}}
	dragging := ""

	// drop moves the dragged row to where the pointer was let go: before the
	// first other row whose middle is below the pointer.
	drop := func(y float64) {
		rest := slices.DeleteFunc(slices.Clone(rows.PeekAll()), func(s string) bool { return s == dragging })
		at := len(rest)
		for i, s := range rest {
			if box := refs[s].BoundingRect(); y < box.Top+box.Height/2 {
				at = i
				break
			}
		}
		rest = slices.Insert(rest, at, dragging)
		dragging = ""
		rows.SetAll(rest)
		order.Set(strings.Join(rest, ","))
	}

	return h.Main(
		h.Input(h.ID("nodigit"), h.Type("text"), h.BindValue(letters),
			h.OnBeforeInput(func(e h.Event) {
				if strings.ContainsAny(e.InputData(), "0123456789") {
					e.PreventDefault()
				}
			}),
		),
		h.Ul(anim.ForFLIP(rows, anim.FLIPOpts{}, func(_ context.Context, row rx.Read[string], _ rx.Read[int]) h.Node {
			name := row.Get(rx.Untracked())
			return h.Li(h.ID("row"+name), h.Ref(refs[name]), dragRow,
				h.OnPointerDown(func(e h.Event) {
					dragging = name
					refs[name].SetPointerCapture(e.PointerID())
				}),
				h.OnPointerUp(func(e h.Event) {
					if dragging != "" {
						drop(e.ClientY())
					}
				}),
				h.T(name),
			)
		})),
	)
}
