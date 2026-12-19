package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// seatInput, waitInput and resInput are the typed form values.
type seatInput struct {
	Table, Covers int
	Guest, Server string
}

type waitInput struct {
	Name  string
	Size  int
	Quote int
}

type resInput struct {
	Name, Time, Phone, Note string
	Size                    int
}

var (
	seatTable  = rx.NewLens(func(s seatInput) int { return s.Table }, func(s *seatInput, v int) { s.Table = v })
	seatCovers = rx.NewLens(func(s seatInput) int { return s.Covers }, func(s *seatInput, v int) { s.Covers = v })
	seatGuest  = rx.NewLens(func(s seatInput) string { return s.Guest }, func(s *seatInput, v string) { s.Guest = v })
	seatServer = rx.NewLens(func(s seatInput) string { return s.Server }, func(s *seatInput, v string) { s.Server = v })
	waitName   = rx.NewLens(func(s waitInput) string { return s.Name }, func(s *waitInput, v string) { s.Name = v })
	waitSize   = rx.NewLens(func(s waitInput) int { return s.Size }, func(s *waitInput, v int) { s.Size = v })
	waitQuote  = rx.NewLens(func(s waitInput) int { return s.Quote }, func(s *waitInput, v int) { s.Quote = v })
	resName    = rx.NewLens(func(s resInput) string { return s.Name }, func(s *resInput, v string) { s.Name = v })
	resSize    = rx.NewLens(func(s resInput) int { return s.Size }, func(s *resInput, v int) { s.Size = v })
	resTime    = rx.NewLens(func(s resInput) string { return s.Time }, func(s *resInput, v string) { s.Time = v })
	resPhone   = rx.NewLens(func(s resInput) string { return s.Phone }, func(s *resInput, v string) { s.Phone = v })
	resNote    = rx.NewLens(func(s resInput) string { return s.Note }, func(s *resInput, v string) { s.Note = v })
)

// phoneOK accepts digits, spaces, dashes, brackets and a leading plus, 7 to 18 characters.
func phoneOK(s string) string {
	if s == "" {
		return ""
	}
	digits := 0
	for i, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == ' ' || r == '-' || r == '(' || r == ')' || (r == '+' && i == 0):
		default:
			return "v.phone"
		}
	}
	if digits < 7 || digits > 15 {
		return "v.phone"
	}
	return ""
}

// parseClock turns "19:30" into seconds after midnight.
func parseClock(s string) (int64, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	h, e1 := strconv.Atoi(s[:2])
	m, e2 := strconv.Atoi(s[3:])
	if e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return int64(h*3600 + m*60), true
}

// floorDialogs owns the dialogs opened from the floor.
type floorDialogs struct {
	ctx                                context.Context
	st                                 *Store
	seatDlg, waitDlg, resDlg, mergeDlg *a11y.Dialog
	moveDlg                            *a11y.Dialog
	moveFrom, moveTo                   *rx.Signal[string]
	seat                               *validate.TypedForm[seatInput]
	wait                               *validate.TypedForm[waitInput]
	res                                *validate.TypedForm[resInput]
	seatWait                           *rx.Signal[int]
	seatRes                            *rx.Signal[int]
	mergeA, mergeB                     *rx.Signal[string]
}

func newFloorDialogs(ctx context.Context, st *Store) *floorDialogs {
	d := &floorDialogs{ctx: ctx, st: st,
		seatDlg:  a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true}),
		waitDlg:  a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true}),
		resDlg:   a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true}),
		mergeDlg: a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true}),
		moveDlg:  a11y.NewDialog(ctx, a11y.DialogOptions{CloseOnBackdrop: true}), moveFrom: rx.New(""), moveTo: rx.New(""),
		seatWait: rx.New(0), seatRes: rx.New(0), mergeA: rx.New(""), mergeB: rx.New("")}
	d.seat = validate.NewTypedForm(ctx, seatInput{Covers: 2, Server: "s1"})
	d.wait = validate.NewTypedForm(ctx, waitInput{Size: 2, Quote: 15})
	d.res = validate.NewTypedForm(ctx, resInput{Size: 2, Time: "20:30"})
	return d
}

// tap is the primary action of a table tile.
func (d *floorDialogs) tap(t TableView) {
	switch t.Status {
	case pos.Free:
		d.openSeat(t.ID, min(2, t.Seats), "", 0, 0)
	case pos.Reserved:
		for _, r := range d.st.W.Res {
			if r.ID == t.Reservation {
				d.openSeat(t.ID, r.Size, r.Name, 0, r.ID)
				return
			}
		}
		d.openSeat(t.ID, 2, "", 0, 0)
	case pos.NeedsCleaning:
		if d.st.Do(func(w *pos.World) error { return w.Clean(t.ID) }) {
			a11y.Announce(d.ctx, i18n.T(d.ctx, "floor.cleaned", i18n.Str("table", t.Name)), a11y.Polite)
		}
	default:
		router.Go(d.ctx, "/tables/"+strconv.Itoa(t.ID))
	}
}

func (d *floorDialogs) openSeat(table, covers int, guest string, waitID, resID int) {
	if table == 0 {
		for _, t := range d.st.W.Tables {
			if t.Status == pos.Free && t.MergedInto == 0 && t.Seats >= covers {
				table = t.ID
				break
			}
		}
	}
	d.seatWait.Set(waitID)
	d.seatRes.Set(resID)
	f := d.seat
	f.Reset()
	st := f.Store()
	st.Set(seatInput{Table: table, Covers: covers, Guest: guest, Server: "s1"})
	d.seatDlg.Show()
}

func (d *floorDialogs) openWait() { d.wait.Reset(); d.waitDlg.Show() }
func (d *floorDialogs) openRes()  { d.res.Reset(); d.resDlg.Show() }
func (d *floorDialogs) openMerge() {
	d.mergeA.Set("")
	d.mergeB.Set("")
	d.mergeDlg.Show()
}

func (d *floorDialogs) render(ctx context.Context) h.Node {
	return h.Fragment(d.renderSeat(ctx), d.renderWait(ctx), d.renderRes(ctx), d.renderMerge(ctx), d.renderMove(ctx))
}

func (d *floorDialogs) freeTables() rx.Getter[[]TableView] {
	return func(t *rx.Track) []TableView {
		var out []TableView
		for _, tb := range d.st.Tables.All(t) {
			if (tb.Status == pos.Free || tb.Status == pos.Reserved) && tb.MergedInto == 0 {
				out = append(out, tb)
			}
		}
		return out
	}
}

func (d *floorDialogs) renderSeat(ctx context.Context) h.Node {
	f := d.seat
	table := validate.RegisterField(f, "table", seatTable, validate.Range(1, 999, "v.table"))
	covers := validate.RegisterField(f, "covers", seatCovers, validate.Range(1, 20, "v.covers"))
	guest := validate.RegisterField(f, "guest", seatGuest, validate.MaxLen(40, "v.long"))
	server := validate.RegisterField(f, "server", seatServer)
	tableAd, coversAd := validate.IntFieldAdapter(table), validate.IntFieldAdapter(covers)
	submit := f.Submit(ctx, func(ctx context.Context, in seatInput) error {
		wid, rid := d.seatWait.Peek(), d.seatRes.Peek()
		ok := d.st.Do(func(w *pos.World) error {
			if _, err := w.Seat(in.Table, in.Covers, in.Server, in.Guest); err != nil {
				return err
			}
			if wid != 0 {
				w.RemoveWait(wid)
			}
			if rid != 0 {
				w.CancelReservation(rid)
			}
			return nil
		})
		if ok {
			d.seatDlg.Close()
			router.Go(d.ctx, "/tables/"+strconv.Itoa(in.Table))
		}
		return nil
	})
	return modal(ctx, d.seatDlg, i18n.BindT(ctx, "seat.title"), false, func(ctx context.Context) h.Node {
		return h.Form(colFlex, h.TestID("seat-form"), h.Attr("novalidate", "novalidate"), h.Submit(submit),
			h.Div(formGrid,
				fieldRow(ctx, "seat.table", tableAd, func(extra ...h.Item) h.Node {
					return h.Select(append(append([]h.Item{input, h.TestID("seat-table")}, extra...),
						h.ForValues(d.freeTables(), func(_ context.Context, tb TableView) h.Node {
							return h.Option(h.Value(strconv.Itoa(tb.ID)), h.T(tb.Name+" · "+strconv.Itoa(tb.Seats)))
						}))...)
				}, ""),
				fieldRow(ctx, "seat.covers", coversAd, inputControl("number", h.Attr("inputmode", "numeric"), h.Attr("min", "1"), h.Attr("max", "20")), "seat.covers_hint"),
				fieldRow(ctx, "seat.guest", guest, inputControl("text", h.Attr("autocomplete", "off")), ""),
				fieldRow(ctx, "seat.server", server, func(extra ...h.Item) h.Node {
					opts := make([]h.Item, 0, 3)
					for _, s := range d.st.W.Staff {
						if s.Role != pos.Manager {
							opts = append(opts, h.Option(h.Value(s.ID), h.T(s.Name)))
						}
					}
					return h.Select(append(append([]h.Item{input}, extra...), opts...)...)
				}, "")),
			dialogButtons(ctx, d.seatDlg, "floor.seat", f.IsSubmitting))
	})
}

func (d *floorDialogs) renderWait(ctx context.Context) h.Node {
	f := d.wait
	name := validate.RegisterField(f, "name", waitName, validate.Required("v.required"), validate.MinLen(2, "v.short"), validate.MaxLen(40, "v.long"))
	size := validate.RegisterField(f, "size", waitSize, validate.Range(1, 20, "v.covers"))
	quote := validate.RegisterField(f, "quote", waitQuote, validate.Range(0, 180, "v.quote"))
	sizeAd, quoteAd := validate.IntFieldAdapter(size), validate.IntFieldAdapter(quote)
	submit := f.Submit(ctx, func(_ context.Context, in waitInput) error {
		if d.st.Do(func(w *pos.World) error { _, err := w.AddWait(in.Name, in.Size, in.Quote); return err }) {
			d.waitDlg.Close()
			d.st.Notify("wait.added", in.Name)
		}
		return nil
	})
	return modal(ctx, d.waitDlg, i18n.BindT(ctx, "wait.add_title"), false, func(ctx context.Context) h.Node {
		return h.Form(colFlex, h.TestID("wait-form"), h.Attr("novalidate", "novalidate"), h.Submit(submit),
			h.Div(formGrid,
				h.Div(spanAll, fieldRow(ctx, "wait.name", name, inputControl("text", h.Attr("autocomplete", "off")), "")),
				fieldRow(ctx, "wait.size", sizeAd, inputControl("number", h.Attr("inputmode", "numeric"), h.Attr("min", "1")), ""),
				fieldRow(ctx, "wait.quote", quoteAd, inputControl("number", h.Attr("inputmode", "numeric"), h.Attr("min", "0")), "wait.quote_hint")),
			dialogButtons(ctx, d.waitDlg, "wait.add", f.IsSubmitting))
	})
}

func (d *floorDialogs) renderRes(ctx context.Context) h.Node {
	f := d.res
	name := validate.RegisterField(f, "name", resName, validate.Required("v.required"), validate.MinLen(2, "v.short"), validate.MaxLen(40, "v.long"))
	size := validate.RegisterField(f, "size", resSize, validate.Range(1, 20, "v.covers"))
	when := validate.RegisterField(f, "time", resTime, validate.Custom(func(s string) string {
		secs, ok := parseClock(s)
		if !ok {
			return "v.time"
		}
		if d.st.W.Now/86400*86400+secs < d.st.W.Now {
			return "v.past"
		}
		return ""
	}))
	phone := validate.RegisterField(f, "phone", resPhone, validate.Custom(phoneOK))
	note := validate.RegisterField(f, "note", resNote, validate.MaxLen(120, "v.long"))
	sizeAd := validate.IntFieldAdapter(size)
	submit := f.Submit(ctx, func(_ context.Context, in resInput) error {
		secs, _ := parseClock(in.Time)
		at := d.st.W.Now/86400*86400 + secs
		if d.st.Do(func(w *pos.World) error {
			_, err := w.AddReservation(in.Name, in.Size, at, in.Phone, in.Note)
			return err
		}) {
			d.resDlg.Close()
			d.st.Notify("res.added", in.Name+" · "+in.Time)
		}
		return nil
	})
	return modal(ctx, d.resDlg, i18n.BindT(ctx, "res.add_title"), false, func(ctx context.Context) h.Node {
		return h.Form(colFlex, h.TestID("res-form"), h.Attr("novalidate", "novalidate"), h.Submit(submit),
			h.Div(formGrid,
				h.Div(spanAll, fieldRow(ctx, "res.name", name, inputControl("text", h.Attr("autocomplete", "off")), "")),
				fieldRow(ctx, "res.size", sizeAd, inputControl("number", h.Attr("inputmode", "numeric"), h.Attr("min", "1")), ""),
				fieldRow(ctx, "res.time", when, inputControl("time"), "res.time_hint"),
				fieldRow(ctx, "res.phone", phone, inputControl("tel", h.Attr("autocomplete", "off")), ""),
				fieldRow(ctx, "res.note", note, inputControl("text"), "")),
			dialogButtons(ctx, d.resDlg, "res.add", f.IsSubmitting))
	})
}

func (d *floorDialogs) renderMerge(ctx context.Context) h.Node {
	pick := func(sig *rx.Signal[string], labelKey string, ok func(TableView) bool) h.Node {
		id := a11y.UseID(ctx, "m")
		return h.Div(field, h.Label(h.HtmlFor(id), tr(ctx, labelKey)),
			h.Select(input, h.ID(id), h.BindSelect(sig),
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
	merge := func() {
		a, _ := strconv.Atoi(d.mergeA.Peek())
		b, _ := strconv.Atoi(d.mergeB.Peek())
		if d.st.Do(func(w *pos.World) error { return w.Merge(a, b) }) {
			d.mergeDlg.Close()
			a11y.Announce(ctx, i18n.T(ctx, "floor.merged"), a11y.Polite)
		}
	}
	split := func() {
		a, _ := strconv.Atoi(d.mergeA.Peek())
		if d.st.Do(func(w *pos.World) error { return w.Split(a) }) {
			d.mergeDlg.Close()
			a11y.Announce(ctx, i18n.T(ctx, "floor.split_done"), a11y.Polite)
		}
	}
	return modal(ctx, d.mergeDlg, i18n.BindT(ctx, "floor.merge_title"), false, func(ctx context.Context) h.Node {
		return h.Div(colFlex, h.TestID("merge-form"),
			h.P(muted, tr(ctx, "floor.merge_help")),
			h.Div(formGrid, pick(d.mergeA, "floor.merge_a", func(tb TableView) bool {
				return tb.MergedInto == 0 && (tb.Seats > tb.BaseSeats || tb.Status == pos.Free || tb.Status == pos.Seated || tb.Status == pos.Ordering)
			}), pick(d.mergeB, "floor.merge_b", func(tb TableView) bool { return tb.MergedInto == 0 && tb.Status == pos.Free })),
			h.Div(dialogFoot,
				h.Button(btnBase, h.Type("button"), h.Click(d.mergeDlg.Close), tr(ctx, "action.cancel")),
				h.Button(btnBase, h.Type("button"), h.TestID("split-confirm"), h.Click(split), tr(ctx, "floor.split")),
				h.Button(btnPrimary, h.Type("button"), h.TestID("merge-confirm"), h.Click(merge), tr(ctx, "floor.merge"))))
	})
}
