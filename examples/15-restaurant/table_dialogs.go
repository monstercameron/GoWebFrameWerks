package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// reasonIDs are the reasons a manager can record for a void, comp or discount.
var reasonIDs = []string{"wrong_order", "changed_mind", "quality", "late", "staff_error", "goodwill", "promo"}

// reasonLabel translates a stored reason id; free text passes through.
func reasonLabel(ctx context.Context, t *rx.Track, id string) string {
	if id == "" {
		return ""
	}
	if s := tt(ctx, t, "reason."+id); s != "reason."+id {
		return s
	}
	return id
}

// lineDialog edits one order line and hosts the manager-only actions on it:
// void, comp and the order discount.
type lineDialog struct {
	ctx     context.Context
	st      *Store
	orderID func() int
	dlg     *dialogState
	disc    *dialogState
	line    *rx.Signal[int]
	seat    *rx.Signal[string]
	course  *rx.Signal[string]
	note    *rx.Signal[string]
	reason  *rx.Signal[string]
	pct     *rx.Signal[int]
	fixed   *rx.Signal[string]
}

func newLineDialog(ctx context.Context, st *Store, orderID func() int) *lineDialog {
	return &lineDialog{ctx: ctx, st: st, orderID: orderID,
		dlg:  newDialog(),
		disc: newDialog(),
		line: rx.New(0), seat: rx.New("0"), course: rx.New("1"), note: rx.New(""), reason: rx.New(""), pct: rx.New(0), fixed: rx.New("")}
}

func (d *lineDialog) current() (pos.Line, bool) {
	o := d.st.W.OrderByID(d.orderID())
	if o == nil {
		return pos.Line{}, false
	}
	for _, l := range o.Lines {
		if l.ID == d.line.Peek() {
			return l, true
		}
	}
	return pos.Line{}, false
}

func (d *lineDialog) open(id int) {
	d.line.Set(id)
	l, ok := d.current()
	if !ok {
		return
	}
	d.seat.Set(strconv.Itoa(l.Seat))
	d.course.Set(strconv.Itoa(l.Course))
	d.note.Set(l.Note)
	d.reason.Set("")
	d.dlg.Show()
}

func (d *lineDialog) openDiscount() {
	if o := d.st.W.OrderByID(d.orderID()); o != nil {
		d.reason.Set(o.Discount.Reason)
		d.pct.Set(int(o.Discount.Percent) / 100)
		d.fixed.Set("")
	}
	d.disc.Show()
}

func (d *lineDialog) role() pos.Role { return d.st.CurrentRole(rx.Untracked()) }

func reasonSelect(ctx context.Context, sig *rx.Signal[string], id string) h.Node {
	opts := make([]kit.Option, 0, len(reasonIDs)+1)
	opts = append(opts, kit.Option{Value: "", Label: msg("reason.choose")})
	for _, r := range reasonIDs {
		opts = append(opts, kit.Option{Value: r, Label: msg("reason." + r)})
	}
	return pickField(ctx, id, msg("reason.label"), sig, opts)
}

func (d *lineDialog) render(ctx context.Context) h.Node {
	return h.Fragment(d.renderLine(ctx), d.renderDiscount(ctx))
}

func (d *lineDialog) renderLine(ctx context.Context) h.Node {
	st := d.st
	isDraft := func(t *rx.Track) bool {
		d.line.Get(t)
		l, ok := d.current()
		return ok && l.State == pos.LineDraft
	}
	save := func() {
		seat, _ := strconv.Atoi(d.seat.Peek())
		course, _ := strconv.Atoi(d.course.Peek())
		oid, lid, note := d.orderID(), d.line.Peek(), d.note.Peek()
		if st.Undoable(oid, "edit", func(w *pos.World) error { return w.SetLine(oid, lid, seat, course, note) }) {
			d.dlg.Close()
		}
	}
	manager := func(f func(w *pos.World, oid, lid int, reason string) error, label string) func() {
		return func() {
			oid, lid, reason := d.orderID(), d.line.Peek(), d.reason.Peek()
			role := d.role()
			if st.Undoable(oid, label, func(w *pos.World) error {
				if role != pos.Manager {
					return &pos.Error{Code: "manager_only"}
				}
				return f(w, oid, lid, reason)
			}) {
				d.dlg.Close()
			}
		}
	}
	void := manager(func(w *pos.World, oid, lid int, r string) error { return w.Void(oid, lid, r, pos.Manager) }, "void")
	comp := manager(func(w *pos.World, oid, lid int, r string) error { return w.Comp(oid, lid, r, pos.Manager) }, "comp")
	remove := func() {
		oid, lid := d.orderID(), d.line.Peek()
		if st.Undoable(oid, "remove", func(w *pos.World) error { return w.RemoveLine(oid, lid) }) {
			d.dlg.Close()
		}
	}
	notManager := func(t *rx.Track) bool { return !st.Can(t, pos.Manager) }
	return modal(ctx, d.dlg, i18n.BindT(ctx, "order.edit_line"), false, []widgets.Action{{ID: "close", Label: msg("action.close"), Variant: kit.Ghost, OnClick: d.dlg.Close}}, func(ctx context.Context) h.Node {
		seats := make([]kit.Option, 0, 8)
		if o := st.W.OrderByID(d.orderID()); o != nil {
			for i := 0; i <= o.Covers; i++ {
				label := msg("order.shared")
				if i > 0 {
					label = msg("order.seat_n", i18n.Int("n", i))
				}
				seats = append(seats, kit.Option{Value: strconv.Itoa(i), Label: label})
			}
		}
		courses := make([]kit.Option, 0, 4)
		for c := 0; c <= 3; c++ {
			courses = append(courses, kit.Option{Value: strconv.Itoa(c), Label: msg("course." + strconv.Itoa(c))})
		}
		return h.Div(colFlex, h.TestID("line-dialog"),
			h.Div(strong, h.Text(func(t *rx.Track) string {
				l, _ := d.current()
				return st.ItemName(t, l.Item)
			})),
			h.IfElse(isDraft, func(ctx context.Context) h.Node {
				return h.Div(colFlex,
					h.Div(formGrid,
						kit.Select(ctx, kit.SelectOpts{Common: kit.Common{ID: "e-seat"}, Label: msg("order.seat"), Value: d.seat, Options: seats}),
						kit.Select(ctx, kit.SelectOpts{Common: kit.Common{ID: "e-course"}, Label: msg("order.course"), Value: d.course, Options: courses}),
						h.Div(spanAll, kit.TextField(ctx, kit.TextFieldOpts{Common: kit.Common{ID: "e-note", Attrs: testID("e-note")}, Label: msg("order.note"), Value: d.note, MaxLength: 80, Autocomplete: "off"}))),
					h.Div(dialogFoot,
						button(ctx, "line-remove", kit.Danger, msg("action.remove"), "trash", remove),
						button(ctx, "line-save", kit.Primary, msg("action.save"), "", save)))
			}, func(ctx context.Context) h.Node {
				return h.Div(colFlex,
					h.P(muted, tr(ctx, "order.sent_help")),
					reasonSelect(ctx, d.reason, "void-reason"),
					h.Div(fieldError, h.Role("note"), h.Text(func(t *rx.Track) string {
						if notManager(t) {
							return i18n.BindT(ctx, "order.manager_only")(t)
						}
						return ""
					})),
					h.Div(dialogFoot,
						kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Disabled: func(t *rx.Track) bool { return notManager(t) || d.reason.Get(t) == "" }, Attrs: testID("line-comp")},
							Label: msg("order.comp"), Variant: kit.Secondary, Leading: glyph("star"), OnClick: comp}),
						kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Disabled: func(t *rx.Track) bool { return notManager(t) || d.reason.Get(t) == "" }, Attrs: testID("line-void")},
							Label: msg("order.void"), Variant: kit.Danger, Leading: glyph("x"), OnClick: void})))
			}))
	})
}

func (d *lineDialog) renderDiscount(ctx context.Context) h.Node {
	st := d.st
	apply := func(disc pos.Discount) {
		oid, role := d.orderID(), d.role()
		if st.Undoable(oid, "discount", func(w *pos.World) error { return w.ApplyDiscount(oid, disc, role) }) {
			d.disc.Close()
		}
	}
	submit := func() {
		if p := d.pct.Peek(); p > 0 {
			apply(pos.Discount{Reason: d.reason.Peek(), Percent: money.BasisPoints(p * 100)})
			return
		}
		cur := money.CurrencyByCode(st.Settings.Peek().Currency)
		if amt, ok := cur.Parse(d.fixed.Peek()); ok && amt > 0 {
			apply(pos.Discount{Reason: d.reason.Peek(), Fixed: amt})
			return
		}
		apply(pos.Discount{})
	}
	return modal(ctx, d.disc, i18n.BindT(ctx, "order.discount"), false,
		[]widgets.Action{cancelAction(d.disc), confirmAction("disc-apply", msg("action.confirm"), kit.Primary, "", nil, submit)},
		func(ctx context.Context) h.Node {
			presets := []int{0, 5, 10, 15, 20, 50, 100}
			pct := mirror(ctx, func(t *rx.Track) string { return strconv.Itoa(d.pct.Get(t)) }, func(v string) {
				n, _ := strconv.Atoi(v)
				d.pct.Set(n)
				d.fixed.Set("")
			})
			options := make([]kit.Option, 0, len(presets))
			for _, p := range presets {
				options = append(options, kit.Option{Value: strconv.Itoa(p), Label: kit.Lit(strconv.Itoa(p) + "%"), Attrs: testID("disc-" + strconv.Itoa(p))})
			}
			return h.Div(colFlex, h.TestID("discount-dialog"),
				h.P(muted, tr(ctx, "discount.help")),
				kit.Segmented(ctx, kit.SegmentedOpts{Label: msg("discount.percent"), Value: pct, Options: options, Wrap: true}),
				kit.TextField(ctx, kit.TextFieldOpts{Common: kit.Common{ID: "disc-fixed"}, Label: msg("discount.fixed"), Value: d.fixed, InputMode: "decimal", Autocomplete: "off",
					OnInput: func(string) { d.pct.Set(0) }}),
				reasonSelect(ctx, d.reason, "disc-reason"))
		})
}
