package pos

import (
	"maps"
	"slices"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/wire"
)

// wireVersion is bumped whenever the encoded layout changes, so old saves are
// ignored rather than misread.
const wireVersion = 1

// Encode writes the whole world. Map entries are written in key order, so
// equal worlds encode to equal bytes. The menu is not written.
func (w *World) Encode(out *wire.Writer) {
	out.Int(wireVersion)
	out.Int(w.Now)
	encSettings(out, w.Settings)
	encStaff(out, w.Staff)
	out.Len(len(w.Tables))
	for _, t := range w.Tables {
		encTable(out, t)
	}
	encWaitRes(out, w)
	ids := slices.Sorted(maps.Keys(w.Orders))
	out.Len(len(ids))
	for _, id := range ids {
		out.Int(int64(id))
		encOrder(out, w.Orders[id])
	}
	out.Len(len(w.Tickets))
	for _, t := range w.Tickets {
		encTicket(out, t)
	}
	encSoldOut(out, w.SoldOut)
	EncodeRecords(out, w.Closed)
	encRefunds(out, w.Refunds)
	encNext(out, w.Next)
	out.Uint(w.Rev)
}

func encStaff(out *wire.Writer, staff []Staff) {
	out.Len(len(staff))
	for _, s := range staff {
		out.Str(s.ID)
		out.Str(s.Name)
		out.Str(string(s.Role))
	}
}

func decStaff(in *wire.Reader) []Staff {
	n := in.Len()
	staff := alloc[Staff](n)
	for i := 0; i < n; i++ {
		staff = append(staff, Staff{ID: in.Str(), Name: in.Str(), Role: Role(in.Str())})
	}
	return staff
}

func encWaitRes(out *wire.Writer, w *World) {
	out.Len(len(w.Wait))
	for _, e := range w.Wait {
		out.Int(int64(e.ID))
		out.Str(e.Name)
		out.Int(int64(e.Size))
		out.Int(e.Since)
		out.Int(int64(e.Quote))
		out.Uint(e.Rev)
	}
	out.Len(len(w.Res))
	for _, r := range w.Res {
		out.Int(int64(r.ID))
		out.Str(r.Name)
		out.Int(int64(r.Size))
		out.Int(r.At)
		out.Str(r.Phone)
		out.Str(r.Note)
		out.Int(int64(r.Table))
		out.Bool(r.Done)
		out.Uint(r.Rev)
	}
}

func decWaitRes(in *wire.Reader, w *World) {
	n := in.Len()
	w.Wait = alloc[WaitEntry](n)
	for i := 0; i < n; i++ {
		w.Wait = append(w.Wait, WaitEntry{ID: int(in.Int()), Name: in.Str(), Size: int(in.Int()), Since: in.Int(), Quote: int(in.Int()), Rev: in.Uint()})
	}
	n = in.Len()
	w.Res = alloc[Reservation](n)
	for i := 0; i < n; i++ {
		w.Res = append(w.Res, Reservation{ID: int(in.Int()), Name: in.Str(), Size: int(in.Int()), At: in.Int(), Phone: in.Str(), Note: in.Str(), Table: int(in.Int()), Done: in.Bool(), Rev: in.Uint()})
	}
}

func encSoldOut(out *wire.Writer, m map[string]bool) {
	sold := slices.Sorted(maps.Keys(m))
	out.Len(len(sold))
	for _, k := range sold {
		out.Str(k)
		out.Bool(m[k])
	}
}

func decSoldOut(in *wire.Reader) map[string]bool {
	m := map[string]bool{}
	n := in.Len()
	for i := 0; i < n; i++ {
		k := in.Str()
		m[k] = in.Bool()
	}
	return m
}

func encRefunds(out *wire.Writer, refunds []Refund) {
	out.Len(len(refunds))
	for _, r := range refunds {
		encRecord(out, r.Record)
		out.Str(r.Reason)
		out.Int(r.At)
	}
}

func decRefunds(in *wire.Reader) []Refund {
	n := in.Len()
	refunds := alloc[Refund](n)
	for i := 0; i < n; i++ {
		refunds = append(refunds, Refund{Record: decRecord(in), Reason: in.Str(), At: in.Int()})
	}
	return refunds
}

func encNext(out *wire.Writer, c Counters) {
	for _, v := range [...]int{c.Order, c.Ticket, c.Payment, c.Wait, c.Res, c.Record} {
		out.Int(int64(v))
	}
}

func decNext(in *wire.Reader) Counters {
	return Counters{Order: int(in.Int()), Ticket: int(in.Int()), Payment: int(in.Int()), Wait: int(in.Int()), Res: int(in.Int()), Record: int(in.Int())}
}

// EncodeRecords writes closed-bill records.
func EncodeRecords(out *wire.Writer, recs []Record) {
	out.Len(len(recs))
	for _, r := range recs {
		encRecord(out, r)
	}
}

// DecodeRecords reads records written by EncodeRecords.
func DecodeRecords(in *wire.Reader) []Record {
	n := in.Len()
	recs := alloc[Record](n)
	for i := 0; i < n; i++ {
		recs = append(recs, decRecord(in))
	}
	return recs
}

// Decode reads a world written by Encode. The caller sets Menu afterwards.
func Decode(in *wire.Reader) (*World, error) {
	if in.Int() != wireVersion {
		return nil, wire.ErrCorrupt
	}
	w := &World{Orders: map[int]*Order{}, SoldOut: map[string]bool{}, Changes: Changes{All: true}}
	w.Now = in.Int()
	w.Settings = decSettings(in)
	w.Staff = decStaff(in)
	n := in.Len()
	w.Tables = alloc[Table](n)
	for i := 0; i < n; i++ {
		w.Tables = append(w.Tables, decTable(in))
	}
	decWaitRes(in, w)
	n = in.Len()
	for i := 0; i < n; i++ {
		id := int(in.Int())
		w.Orders[id] = decOrder(in)
	}
	n = in.Len()
	w.Tickets = alloc[Ticket](n)
	for i := 0; i < n; i++ {
		w.Tickets = append(w.Tickets, decTicket(in))
	}
	w.SoldOut = decSoldOut(in)
	w.Closed = DecodeRecords(in)
	w.Refunds = decRefunds(in)
	w.Next = decNext(in)
	w.Rev = in.Uint()
	return w, in.Err()
}

func encTable(out *wire.Writer, t Table) {
	out.Int(int64(t.ID))
	out.Str(t.Name)
	out.Str(string(t.Section))
	out.Str(string(t.Shape))
	for _, v := range [...]int{t.BaseSeats, t.Seats, t.X, t.Y, t.W, t.H, int(t.Status), t.Covers} {
		out.Int(int64(v))
	}
	out.Str(t.Server)
	out.Str(t.Guest)
	out.Int(t.SeatedAt)
	for _, v := range [...]int{t.Order, t.MergedInto, t.Reservation} {
		out.Int(int64(v))
	}
	out.Uint(t.Rev)
}

func decTable(in *wire.Reader) Table {
	var t Table
	t.ID, t.Name, t.Section, t.Shape = int(in.Int()), in.Str(), Section(in.Str()), Shape(in.Str())
	t.BaseSeats, t.Seats, t.X, t.Y, t.W, t.H = int(in.Int()), int(in.Int()), int(in.Int()), int(in.Int()), int(in.Int()), int(in.Int())
	t.Status, t.Covers = Status(in.Int()), int(in.Int())
	t.Server, t.Guest, t.SeatedAt = in.Str(), in.Str(), in.Int()
	t.Order, t.MergedInto, t.Reservation, t.Rev = int(in.Int()), int(in.Int()), int(in.Int()), in.Uint()
	return t
}

func encSettings(out *wire.Writer, s Settings) {
	out.Str(s.Currency)
	out.Bool(s.TaxInclusive)
	for _, v := range []money.BasisPoints{s.FoodRate, s.AlcoholRate, s.ServiceRate} {
		out.Int(int64(v))
	}
	out.Int(int64(s.ServiceMinCovers))
	out.Len(len(s.TipPresets))
	for _, p := range s.TipPresets {
		out.Int(int64(p))
	}
	out.Bool(s.TipOnTotal)
}

func decSettings(in *wire.Reader) Settings {
	var s Settings
	s.Currency, s.TaxInclusive = in.Str(), in.Bool()
	s.FoodRate, s.AlcoholRate, s.ServiceRate = money.BasisPoints(in.Int()), money.BasisPoints(in.Int()), money.BasisPoints(in.Int())
	s.ServiceMinCovers = int(in.Int())
	n := in.Len()
	for i := 0; i < n; i++ {
		s.TipPresets = append(s.TipPresets, int(in.Int()))
	}
	s.TipOnTotal = in.Bool()
	return s
}

func encSel(out *wire.Writer, sel []menu.Sel) {
	out.Len(len(sel))
	for _, s := range sel {
		out.Str(s.Group)
		out.Str(s.Option)
	}
}

func decSel(in *wire.Reader) []menu.Sel {
	n := in.Len()
	if n == 0 {
		return nil
	}
	sel := make([]menu.Sel, 0, n)
	for i := 0; i < n; i++ {
		sel = append(sel, menu.Sel{Group: in.Str(), Option: in.Str()})
	}
	return sel
}

func encOrder(out *wire.Writer, o *Order) {
	out.Int(int64(o.ID))
	out.Int(int64(o.Table))
	out.Str(o.TableName)
	out.Str(o.Server)
	out.Int(int64(o.Covers))
	out.Int(o.Opened)
	out.Len(len(o.Lines))
	for _, l := range o.Lines {
		out.Int(int64(l.ID))
		out.Str(l.Item)
		out.Int(int64(l.Qty))
		out.Int(int64(l.Seat))
		out.Int(int64(l.Course))
		encSel(out, l.Sel)
		out.Str(l.Note)
		out.Int(int64(l.Unit))
		out.Int(int64(l.State))
		out.Bool(l.Comp)
		out.Str(l.Reason)
		out.Int(int64(l.Ticket))
	}
	out.Str(o.Note)
	out.Int(int64(o.NextLine))
	out.Bool(o.Hold)
	out.Int(int64(o.FiredCourse))
	out.Str(o.Discount.Reason)
	out.Int(int64(o.Discount.Percent))
	out.Int(int64(o.Discount.Fixed))
	out.Bool(o.Billing)
	out.Str(o.Split.Mode)
	out.Int(int64(o.Split.N))
	out.Len(len(o.Split.Groups))
	for _, g := range o.Split.Groups {
		out.Len(len(g))
		for _, id := range g {
			out.Int(int64(id))
		}
	}
	out.Len(len(o.Payments))
	for _, p := range o.Payments {
		out.Int(int64(p.ID))
		out.Int(int64(p.Check))
		out.Str(string(p.Tender))
		for _, v := range []money.Amount{p.Applied, p.Tip, p.Tendered, p.Change} {
			out.Int(int64(v))
		}
		out.Str(p.Ref)
		out.Int(p.At)
		out.Bool(p.Refunded)
	}
	out.Bool(o.Paid)
	out.Int(int64(o.Record))
	out.Uint(o.Rev)
}

func decOrder(in *wire.Reader) *Order {
	o := &Order{}
	o.ID, o.Table, o.TableName, o.Server, o.Covers, o.Opened = int(in.Int()), int(in.Int()), in.Str(), in.Str(), int(in.Int()), in.Int()
	n := in.Len()
	o.Lines = alloc[Line](n)
	for i := 0; i < n; i++ {
		var l Line
		l.ID, l.Item, l.Qty, l.Seat, l.Course = int(in.Int()), in.Str(), int(in.Int()), int(in.Int()), int(in.Int())
		l.Sel = decSel(in)
		l.Note, l.Unit, l.State = in.Str(), money.Amount(in.Int()), LineState(in.Int())
		l.Comp, l.Reason, l.Ticket = in.Bool(), in.Str(), int(in.Int())
		o.Lines = append(o.Lines, l)
	}
	o.Note, o.NextLine, o.Hold, o.FiredCourse = in.Str(), int(in.Int()), in.Bool(), int(in.Int())
	o.Discount = Discount{Reason: in.Str(), Percent: money.BasisPoints(in.Int()), Fixed: money.Amount(in.Int())}
	o.Billing = in.Bool()
	o.Split = Split{Mode: in.Str(), N: int(in.Int())}
	n = in.Len()
	for i := 0; i < n; i++ {
		m := in.Len()
		g := make([]int, 0, m)
		for j := 0; j < m; j++ {
			g = append(g, int(in.Int()))
		}
		o.Split.Groups = append(o.Split.Groups, g)
	}
	n = in.Len()
	for i := 0; i < n; i++ {
		var p Payment
		p.ID, p.Check, p.Tender = int(in.Int()), int(in.Int()), Tender(in.Str())
		p.Applied, p.Tip, p.Tendered, p.Change = money.Amount(in.Int()), money.Amount(in.Int()), money.Amount(in.Int()), money.Amount(in.Int())
		p.Ref, p.At, p.Refunded = in.Str(), in.Int(), in.Bool()
		o.Payments = append(o.Payments, p)
	}
	o.Paid, o.Record, o.Rev = in.Bool(), int(in.Int()), in.Uint()
	return o
}

func encTicket(out *wire.Writer, t Ticket) {
	out.Int(int64(t.ID))
	out.Int(int64(t.Order))
	out.Int(int64(t.Table))
	out.Str(t.TableName)
	out.Str(string(t.Station))
	out.Int(int64(t.Course))
	out.Len(len(t.Lines))
	for _, l := range t.Lines {
		out.Int(int64(l.Line))
		out.Str(l.Item)
		out.Int(int64(l.Qty))
		out.Int(int64(l.Seat))
		encSel(out, l.Sel)
		out.Str(l.Note)
		out.Bool(l.Void)
	}
	out.Int(t.Fired)
	out.Bool(t.Done)
	out.Int(t.DoneAt)
	out.Uint(t.Rev)
}

func decTicket(in *wire.Reader) Ticket {
	var t Ticket
	t.ID, t.Order, t.Table, t.TableName = int(in.Int()), int(in.Int()), int(in.Int()), in.Str()
	t.Station, t.Course = menu.Station(in.Str()), int(in.Int())
	n := in.Len()
	t.Lines = alloc[TLine](n)
	for i := 0; i < n; i++ {
		l := TLine{Line: int(in.Int()), Item: in.Str(), Qty: int(in.Int()), Seat: int(in.Int())}
		l.Sel = decSel(in)
		l.Note, l.Void = in.Str(), in.Bool()
		t.Lines = append(t.Lines, l)
	}
	t.Fired, t.Done, t.DoneAt, t.Rev = in.Int(), in.Bool(), in.Int(), in.Uint()
	return t
}

func encRecord(out *wire.Writer, r Record) {
	out.Int(int64(r.ID))
	out.Int(r.Time)
	out.Str(r.Table)
	out.Str(r.Server)
	out.Int(int64(r.Covers))
	out.Int(r.SeatedAt)
	for _, v := range []money.Amount{r.Items, r.Discount, r.NetExTax, r.Tax, r.Service, r.Total, r.Tip, r.Cash, r.Card} {
		out.Int(int64(v))
	}
	for _, v := range r.Cat {
		out.Int(int64(v))
	}
	out.Int(int64(r.Voids))
	out.Int(int64(r.Comps))
	out.Bool(r.Refunded)
}

func decRecord(in *wire.Reader) Record {
	var r Record
	r.ID, r.Time, r.Table, r.Server, r.Covers, r.SeatedAt = int(in.Int()), in.Int(), in.Str(), in.Str(), int(in.Int()), in.Int()
	r.Items, r.Discount, r.NetExTax, r.Tax, r.Service = money.Amount(in.Int()), money.Amount(in.Int()), money.Amount(in.Int()), money.Amount(in.Int()), money.Amount(in.Int())
	r.Total, r.Tip, r.Cash, r.Card = money.Amount(in.Int()), money.Amount(in.Int()), money.Amount(in.Int()), money.Amount(in.Int())
	for i := range r.Cat {
		r.Cat[i] = money.Amount(in.Int())
	}
	r.Voids, r.Comps, r.Refunded = money.Amount(in.Int()), money.Amount(in.Int()), in.Bool()
	return r
}

// alloc returns nil for an empty collection, so a decoded world matches one
// that was never filled.
func alloc[T any](n int) []T {
	if n == 0 {
		return nil
	}
	return make([]T, 0, n)
}
