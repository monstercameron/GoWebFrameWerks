package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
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

// openMoveFrom opens the move dialog with the party to move already chosen.
func (d *floorDialogs) openMoveFrom(from int) {
	d.moveFrom.Set(strconv.Itoa(from))
	d.moveTo.Set("")
	d.moveDlg.Show()
}

// renderMove is the dialog that moves a seated party, with its order, its
// tickets and its server, to a free table.
func (d *floorDialogs) renderMove(ctx context.Context) h.Node {
	move := func() {
		from, _ := strconv.Atoi(d.moveFrom.Peek())
		to, _ := strconv.Atoi(d.moveTo.Peek())
		if d.st.Do(func(w *pos.World) error { return w.Move(from, to) }) {
			d.moveDlg.Close()
			a11y.Announce(ctx, i18n.T(ctx, "floor.moved"), a11y.Polite)
			d.st.Notify("floor.moved", "")
		}
	}
	return modal(ctx, d.moveDlg, i18n.BindT(ctx, "floor.move_title"), false,
		[]widgets.Action{cancelAction(d.moveDlg), confirmAction("move-confirm", msg("floor.move"), kit.Primary, "", nil, move)},
		func(ctx context.Context) h.Node {
			return h.Div(colFlex, h.TestID("move-form"),
				h.P(muted, tr(ctx, "floor.move_help")),
				h.Div(formGrid,
					d.tablePick(ctx, "floor.move_from", msg("floor.move_from"), d.moveFrom, movable),
					d.tablePick(ctx, "floor.move_to", msg("floor.move_to"), d.moveTo, func(tb TableView) bool { return tb.Status == pos.Free && tb.MergedInto == 0 })))
		})
}
