package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// reasonIDs are the reasons a manager can record for a void, comp or discount.
var reasonIDs = []string{"wrong_order", "changed_mind", "quality", "late", "staff_error", "goodwill", "promo"}

var btnToggle = sx("", btnBase, ariaPressed("background: var(--ink); color: var(--bg); border-color: var(--ink)"))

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
	dlg     *a11y.Dialog
	disc    *a11y.Dialog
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
		dlg:  a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true}),
		disc: a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true}),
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
	return h.Div(field, h.Label(h.HtmlFor(id), tr(ctx, "reason.label")),
		h.Select(input, h.ID(id), h.TestID(id), h.BindSelect(sig),
			h.Option(h.Value(""), tr(ctx, "reason.choose")),
			h.ForValues(func(*rx.Track) []string { return reasonIDs }, func(ctx context.Context, r string) h.Node {
				return h.Option(h.Value(r), tr(ctx, "reason."+r))
			})))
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
	seats := func(*rx.Track) []int {
		o := st.W.OrderByID(d.orderID())
		if o == nil {
			return nil
		}
		out := make([]int, 0, o.Covers+1)
		for i := 0; i <= o.Covers; i++ {
			out = append(out, i)
		}
		return out
	}
	notManager := func(t *rx.Track) bool { return !st.Can(t, pos.Manager) }
	return modal(ctx, d.dlg, i18n.BindT(ctx, "order.edit_line"), false, func(ctx context.Context) h.Node {
		return h.Div(colFlex, h.TestID("line-dialog"),
			h.Div(strong, h.Text(func(t *rx.Track) string {
				l, _ := d.current()
				return st.ItemName(t, l.Item)
			})),
			h.IfElse(isDraft, func(ctx context.Context) h.Node {
				return h.Div(colFlex,
					h.Div(formGrid,
						h.Div(field, h.Label(h.HtmlFor("e-seat"), tr(ctx, "order.seat")),
							h.Select(input, h.ID("e-seat"), h.BindSelect(d.seat), h.ForValues(seats, func(ctx context.Context, i int) h.Node {
								return h.Option(h.Value(strconv.Itoa(i)), h.Text(func(t *rx.Track) string {
									if i == 0 {
										return tt(ctx, t, "order.shared")
									}
									return tt(ctx, t, "order.seat_n", i18n.Int("n", i))
								}))
							}))),
						h.Div(field, h.Label(h.HtmlFor("e-course"), tr(ctx, "order.course")),
							h.Select(input, h.ID("e-course"), h.BindSelect(d.course), h.ForValues(func(*rx.Track) []int { return []int{0, 1, 2, 3} }, func(ctx context.Context, c int) h.Node {
								return h.Option(h.Value(strconv.Itoa(c)), tr(ctx, "course."+strconv.Itoa(c)))
							}))),
						h.Div(field, spanAll, h.Label(h.HtmlFor("e-note"), tr(ctx, "order.note")),
							h.Input(input, h.ID("e-note"), h.Type("text"), h.TestID("e-note"), h.Attr("maxlength", "80"), h.Attr("autocomplete", "off"), h.BindValue(d.note)))),
					h.Div(dialogFoot,
						h.Button(btnDanger, h.Type("button"), h.TestID("line-remove"), icon("trash"), tr(ctx, "action.remove"), h.Click(remove)),
						h.Button(btnPrimary, h.Type("button"), h.TestID("line-save"), h.Click(save), tr(ctx, "action.save"))))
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
						h.Button(btnBase, h.Type("button"), h.TestID("line-comp"), h.DisabledIf(func(t *rx.Track) bool { return notManager(t) || d.reason.Get(t) == "" }), h.Click(comp), icon("star"), tr(ctx, "order.comp")),
						h.Button(btnDanger, h.Type("button"), h.TestID("line-void"), h.DisabledIf(func(t *rx.Track) bool { return notManager(t) || d.reason.Get(t) == "" }), h.Click(void), icon("x"), tr(ctx, "order.void"))))
			}),
			h.Div(dialogFoot, h.Button(btnGhost, h.Type("button"), h.Click(d.dlg.Close), tr(ctx, "action.close"))))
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
	return modal(ctx, d.disc, i18n.BindT(ctx, "order.discount"), false, func(ctx context.Context) h.Node {
		presets := []int{0, 5, 10, 15, 20, 50, 100}
		buttons := []h.Item{wrapRow, h.Role("group"), h.BindAttr("aria-label", i18n.BindT(ctx, "discount.percent"))}
		for _, p := range presets {
			p := p
			buttons = append(buttons, h.Button(btnToggle, h.Type("button"), h.TestID("disc-"+strconv.Itoa(p)), h.BindAttr("aria-pressed", boolStr(func(t *rx.Track) bool { return d.pct.Get(t) == p })),
				h.Click(func() { d.pct.Set(p); d.fixed.Set("") }), h.T(strconv.Itoa(p)+"%")))
		}
		return h.Div(colFlex, h.TestID("discount-dialog"),
			h.P(muted, tr(ctx, "discount.help")),
			h.Div(buttons...),
			h.Div(field, h.Label(h.HtmlFor("disc-fixed"), tr(ctx, "discount.fixed")),
				h.Input(input, h.ID("disc-fixed"), h.Type("text"), h.Attr("inputmode", "decimal"), h.Attr("autocomplete", "off"), h.BindValue(d.fixed),
					h.On("input", func(h.Event) { d.pct.Set(0) }))),
			reasonSelect(ctx, d.reason, "disc-reason"),
			h.Div(dialogFoot,
				h.Button(btnBase, h.Type("button"), h.Click(d.disc.Close), tr(ctx, "action.cancel")),
				h.Button(btnPrimary, h.Type("button"), h.TestID("disc-apply"), h.Click(submit), tr(ctx, "action.confirm"))))
	})
}
