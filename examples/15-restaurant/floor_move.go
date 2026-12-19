package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// movable reports whether a table holds a party that can be moved.
func movable(tb TableView) bool {
	return tb.Order != 0 && tb.Status != pos.Paid && tb.Status != pos.NeedsCleaning && tb.MergedInto == 0
}

// openMove opens the move-a-party dialog.
func (d *floorDialogs) openMove() {
	d.moveFrom.Set("")
	d.moveTo.Set("")
	d.moveDlg.Show()
}

// renderMove is the dialog that moves a seated party, with its order, its
// tickets and its server, to a free table.
func (d *floorDialogs) renderMove(ctx context.Context) h.Node {
	pick := func(sig *rx.Signal[string], labelKey string, ok func(TableView) bool) h.Node {
		id := a11y.UseID(ctx, "mv")
		return h.Div(field, h.Label(h.HtmlFor(id), tr(ctx, labelKey)),
			h.Select(input, h.ID(id), h.TestID(labelKey), h.BindSelect(sig),
				h.Option(h.Value(""), tr(ctx, "floor.pick_table")),
				h.ForValues(func(t *rx.Track) []TableView {
					var out []TableView
					for _, tb := range d.st.Tables.All(t) {
						if ok(tb) {
							out = append(out, tb)
						}
					}
					return out
				}, func(_ context.Context, tb TableView) h.Node {
					return h.Option(h.Value(strconv.Itoa(tb.ID)), h.T(tb.Name+" · "+strconv.Itoa(tb.Seats)))
				})))
	}
	move := func() {
		from, _ := strconv.Atoi(d.moveFrom.Peek())
		to, _ := strconv.Atoi(d.moveTo.Peek())
		if d.st.Do(func(w *pos.World) error { return w.Move(from, to) }) {
			d.moveDlg.Close()
			a11y.Announce(ctx, i18n.T(ctx, "floor.moved"), a11y.Polite)
			d.st.Notify("floor.moved", "")
		}
	}
	return modal(ctx, d.moveDlg, i18n.BindT(ctx, "floor.move_title"), false, func(ctx context.Context) h.Node {
		return h.Div(colFlex, h.TestID("move-form"),
			h.P(muted, tr(ctx, "floor.move_help")),
			h.Div(formGrid,
				pick(d.moveFrom, "floor.move_from", movable),
				pick(d.moveTo, "floor.move_to", func(tb TableView) bool { return tb.Status == pos.Free && tb.MergedInto == 0 })),
			h.Div(dialogFoot,
				h.Button(btnBase, h.Type("button"), h.Click(d.moveDlg.Close), tr(ctx, "action.cancel")),
				h.Button(btnPrimary, h.Type("button"), h.TestID("move-confirm"), h.Click(move), tr(ctx, "floor.move"))))
	})
}
