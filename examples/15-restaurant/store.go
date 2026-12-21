package restaurant

import (
	"cmp"
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/money"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/sim"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// seed is the default simulation seed: the date of the demo evening.
const seed = 20261218

// Store is the state layer. The pure domain (pos.World) is the source of truth
// and is mutated only through Do; after every mutation sync reconciles it into
// keyed reactive lists whose rows carry a revision, so a change repaints
// exactly the rows that changed and nothing else.
type Store struct {
	ctx  context.Context
	Menu *menu.Catalog
	W    *pos.World
	Sim  *sim.Sim

	Tables  *rx.KeyedList[int, TableView]
	Orders  *rx.KeyedList[int, pos.Order]
	Tickets *rx.KeyedList[int, pos.Ticket]
	Wait    *rx.KeyedList[int, pos.WaitEntry]
	Res     *rx.KeyedList[int, pos.Reservation]

	// SoldOutRev changes whenever availability changes.
	SoldOutRev *rx.Signal[uint64]
	// ClosedRev changes whenever a bill closes or is refunded.
	ClosedRev *rx.Signal[uint64]
	// Clock is the restaurant time in seconds; ClockMin the same in minutes.
	Clock    *rx.Signal[int64]
	ClockMin *rx.Signal[int64]
	Settings *rx.Signal[pos.Settings]

	RoleSig   *storage.StoredSignal[string]
	ThemePref *storage.StoredSignal[string]
	// LocaleSig is the language the user picked, remembered across reloads. It
	// is empty until a language has been chosen.
	LocaleSig *storage.StoredSignal[string]
	// Following is true while another tab is running the simulation.
	Following *rx.Signal[bool]
	Running   *rx.Signal[bool]
	Speed     *rx.Signal[int]
	Rush      *rx.Signal[bool]

	History *rx.CommandHistory
	Toasts  *a11y.ToastManager
	// HistAll holds the generated bill history that the history screen searches.
	HistAll *rx.KeyedList[int, pos.Record]
	// HistLoad counts how many history bills exist so far.
	HistLoad *rx.Signal[int]
	Perf     *Perf

	// Hidden is true while the browser tab is in the background, which holds
	// the restaurant clock and the simulation.
	Hidden *rx.Signal[bool]
	// Intent is a request made from anywhere in the app that a screen acts on
	// when it is showing: "walkin" opens the seat dialog on the floor.
	Intent *rx.Signal[string]
	// Shortcuts is the keyboard shortcut sheet.
	Shortcuts *dialogState
	photoRev  uint64
	// Photos are the dish photos dropped on a card, by item ID. They live for
	// the page; they are not part of the saved service.
	Photos *rx.Signal[map[string]dishPhoto]

	// SaveErr is empty while saving works, "full" when the browser's storage
	// is out of space and "blocked" when it refuses writes. The service goes on
	// in memory either way.
	SaveErr *rx.Signal[string]

	tab       string
	started   bool
	saveSoon  func()
	broadcast func(string)
	persist   persistState
	// touched is set by sync when it consumed marks, so the caller knows a save
	// is worth scheduling.
	touched bool
	// undoOrders are the orders that recorded undo commands touch. A change
	// from another tab that reaches one of them makes the history unsafe.
	undoOrders map[int]struct{}
}

// eqRev compares rows by their revision.
func eqOrder(a, b pos.Order) bool   { return a.ID == b.ID && a.Rev == b.Rev }
func eqTicket(a, b pos.Ticket) bool { return a.ID == b.ID && a.Rev == b.Rev }

func eqSettings(a, b pos.Settings) bool {
	return a.Currency == b.Currency && a.TaxInclusive == b.TaxInclusive && a.FoodRate == b.FoodRate &&
		a.AlcoholRate == b.AlcoholRate && a.ServiceRate == b.ServiceRate && a.ServiceMinCovers == b.ServiceMinCovers &&
		a.TipOnTotal == b.TipOnTotal && slices.Equal(a.TipPresets, b.TipPresets)
}

// NewStore builds the state layer inside ctx, restoring the saved service when
// there is one and otherwise opening the evening with the simulation warmed
// up so the floor is already alive.
func NewStore(ctx context.Context) *Store {
	m := menu.Default()
	s := &Store{ctx: ctx, Menu: m}
	s.W, s.Sim = freshService(m, seed)
	s.Tables = rx.NewKeyedList(nil, func(t TableView) int { return t.ID })
	s.Orders = rx.NewKeyedListEqual(nil, func(o pos.Order) int { return o.ID }, eqOrder)
	s.Tickets = rx.NewKeyedListEqual(nil, func(t pos.Ticket) int { return t.ID }, eqTicket)
	s.Wait = rx.NewKeyedList(nil, func(e pos.WaitEntry) int { return e.ID })
	s.Res = rx.NewKeyedList(nil, func(r pos.Reservation) int { return r.ID })
	s.SoldOutRev = rx.New(uint64(0))
	s.ClosedRev = rx.New(uint64(0))
	s.Clock = rx.New(s.W.Now)
	s.ClockMin = rx.New(s.W.Now / 60)
	s.Settings = rx.NewEqual(s.W.Settings, eqSettings)
	s.RoleSig = storage.LocalSignal(ctx, "fw.restaurant.role", string(pos.Server))
	s.ThemePref = storage.LocalSignal(ctx, "fw.restaurant.theme", "system")
	s.LocaleSig = storage.LocalSignal(ctx, "fw.restaurant.locale", "")
	s.Following = rx.New(false)
	s.Running = rx.New(false)
	s.Speed = rx.New(10)
	s.Rush = rx.New(false)
	s.History = rx.NewCommandHistory(ctx)
	s.Toasts = a11y.NewToastManager(ctx, a11y.WithMaxToasts(3), a11y.WithDefaultDuration(4500*1e6))
	s.HistAll = rx.NewKeyedList(nil, func(r pos.Record) int { return r.ID })
	s.HistLoad = rx.New(0)
	s.Perf = newPerf(ctx)
	s.SaveErr = rx.New("")
	s.Hidden = rx.New(false)
	s.Intent = rx.New("")
	s.Shortcuts = newDialog()
	s.Photos = newValue(map[string]dishPhoto{})
	s.undoOrders = map[int]struct{}{}
	s.restore()
	// What restore loaded is already in storage, so rebuilding the lists from
	// it must not count as a change to save.
	s.reconcileQuiet()
	return s
}

// freshService opens an evening 50 minutes in, so guests are already seated.
func freshService(m *menu.Catalog, sd uint64) (*pos.World, *sim.Sim) {
	w := pos.NewWorld(m)
	sm := sim.New(sd)
	for i := 0; i < 50; i++ {
		sm.Step(w, 60)
	}
	return w, sm
}

// Reset restarts the evening with a new seed.
func (s *Store) Reset(sd uint64) {
	s.W, s.Sim = freshService(s.Menu, sd)
	s.clearHistory()
	s.Sim.Rush = s.Rush.Peek()
	s.Running.Set(false)
	s.syncAll()
}

// Do runs a domain mutation. Rule violations are shown to the user as a
// translated toast and reported to assistive technology; the return value is
// false when the mutation was refused.
func (s *Store) Do(fn func(w *pos.World) error) bool {
	if err := fn(s.W); err != nil {
		s.Fail(err)
		return false
	}
	s.syncAll()
	return true
}

// clearHistory forgets every undoable command.
func (s *Store) clearHistory() {
	s.History.Clear()
	clear(s.undoOrders)
}

// Fail shows a domain error to the user.
func (s *Store) Fail(err error) {
	code := err.Error()
	arg := ""
	if i := strings.IndexByte(code, ':'); i > 0 {
		code, arg = code[:i], code[i+1:]
	}
	msg := i18n.T(s.ctx, "err."+code, i18n.Str("what", s.groupName(arg)))
	s.Toasts.Push(a11y.ToastItem{Title: i18n.T(s.ctx, "toast.refused"), Message: msg, Level: a11y.ToastError, Duration: 6e9})
}

func (s *Store) groupName(id string) string {
	if g, ok := s.Menu.Groups[id]; ok {
		return g.Name.In(s.Locale())
	}
	return id
}

// Locale returns the active locale without tracking it.
func (s *Store) Locale() string { return i18n.Locale(s.ctx)(rx.Untracked()) }

// Notify pushes a success toast.
func (s *Store) Notify(titleKey, msg string) {
	s.Toasts.Push(a11y.ToastItem{Title: i18n.T(s.ctx, titleKey), Message: msg, Level: a11y.ToastSuccess})
}

// Undoable runs an ordering change on one order and records it so Ctrl+Z can
// take it back. The command stores whole-order snapshots, which is cheap
// because an order is small.
func (s *Store) Undoable(orderID int, label string, fn func(w *pos.World) error) bool {
	before := s.W.SnapshotOrder(orderID)
	if !s.Do(fn) {
		return false
	}
	after := s.W.SnapshotOrder(orderID)
	s.undoOrders[orderID] = struct{}{}
	s.History.Record(rx.Command{
		Label: label,
		Do:    func() { s.W.RestoreOrder(after); s.syncEverything() },
		Undo:  func() { s.W.RestoreOrder(before); s.syncEverything() },
	})
	return true
}

// Undo reverts the last ordering change.
func (s *Store) Undo() {
	if s.History.Undo() {
		a11y.Announce(s.ctx, i18n.T(s.ctx, "announce.undo"), a11y.Polite)
	}
}

// Redo re-applies the last undone ordering change.
func (s *Store) Redo() {
	if s.History.Redo() {
		a11y.Announce(s.ctx, i18n.T(s.ctx, "announce.redo"), a11y.Polite)
	}
}

// syncAll reconciles what the last mutation touched into the reactive lists
// and schedules a save.
func (s *Store) syncAll() {
	s.sync()
	s.touched = false
	s.persist.meta = true
	if s.saveSoon != nil {
		s.saveSoon()
	}
}

// syncEverything rebuilds every projection from the world, for undo and redo,
// and schedules a save. It marks the whole world rather than trusting the
// marks, so it is also the check that the incremental path can be compared to.
func (s *Store) syncEverything() {
	s.W.Changes.All = true
	s.syncAll()
}

// sync reconciles the rows the world marked as changed and returns the number
// of rows that changed, which the performance panel reports. A world that is
// new, loaded or cloned marks everything, which rebuilds every projection.
func (s *Store) sync() int {
	s.persist.note(&s.W.Changes)
	return s.reconcile()
}

// reconcileQuiet rebuilds the projections from marks that came from storage
// or another tab, which are already saved and must not schedule a save.
func (s *Store) reconcileQuiet() {
	s.reconcile()
	s.touched = false
}

// reconcile rebuilds the marked projections and clears the marks.
func (s *Store) reconcile() int {
	d := &s.W.Changes
	if !d.Empty() {
		s.touched = true
	}
	var changed int
	rx.Batch(s.ctx, func() {
		if d.All || !s.syncMarked(&changed) {
			changed = s.syncFull()
		}
		s.Clock.Set(s.W.Now)
		s.ClockMin.Set(s.W.Now / 60)
		s.Settings.Set(s.W.Settings)
		closed := uint64(len(s.W.Closed)) + uint64(len(s.W.Refunds))<<32
		s.ClosedRev.Set(closed)
		var so uint64
		for k := range s.W.SoldOut {
			so += uint64(len(k)) * 31
		}
		s.SoldOutRev.Set(so<<8 | uint64(len(s.W.SoldOut)))
	})
	d.Reset()
	return changed
}

// views builds every projection of the world, in list order.
func (s *Store) views() (tables []TableView, orders []pos.Order, tickets []pos.Ticket, res []pos.Reservation) {
	tables = make([]TableView, len(s.W.Tables))
	for i := range s.W.Tables {
		tables[i] = s.tableView(i)
	}
	ids := make([]int, 0, len(s.W.Orders))
	for id := range s.W.Orders {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	orders = make([]pos.Order, len(ids))
	for i, id := range ids {
		orders[i] = *s.W.Orders[id]
	}
	return tables, orders, s.W.Tickets, s.openReservations()
}

// tableView builds the row of the table at index i.
func (s *Store) tableView(i int) TableView {
	t := s.W.Tables[i]
	v := TableView{Table: t}
	if o := s.W.Orders[t.Order]; o != nil {
		v.Total, v.Lines, v.Pending = orderSummary(o)
	}
	return v
}

func (s *Store) openReservations() []pos.Reservation {
	var res []pos.Reservation
	for _, r := range s.W.Res {
		if !r.Done {
			res = append(res, r)
		}
	}
	return res
}

// syncFull walks the whole world and reconciles every list against it.
func (s *Store) syncFull() int {
	var changed int
	add := func(st rx.ReconcileStats) { changed += st.Updated + st.Inserted + st.Removed }
	tables, orders, tickets, res := s.views()
	add(rx.Reconcile(s.ctx, s.Tables, tables))
	add(rx.ReconcileEqual(s.ctx, s.Orders, orders, eqOrder))
	add(rx.ReconcileEqual(s.ctx, s.Tickets, tickets, eqTicket))
	add(rx.Reconcile(s.ctx, s.Wait, s.W.Wait))
	add(rx.Reconcile(s.ctx, s.Res, res))
	return changed
}

// syncMarked reconciles only the tables, orders, tickets and lists the world
// marked. It reports false, having changed nothing, when the lists do not line
// up with the world and a full rebuild is needed.
func (s *Store) syncMarked(changed *int) bool {
	d := &s.W.Changes
	if s.Tables.PeekLen() != len(s.W.Tables) {
		return false
	}
	for i := range d.Tables {
		if i < 0 || i >= len(s.W.Tables) {
			return false
		}
	}
	for i := range d.Tables {
		v := s.tableView(i)
		if old, ok := s.Tables.PeekAt(i); !ok || old != v {
			s.Tables.SetAt(i, v)
			*changed++
		}
	}
	for id := range d.Orders {
		o := s.W.Orders[id]
		cur, listed := s.Orders.Peek(id)
		switch {
		case o == nil && listed:
			s.Orders.RemoveKey(id)
			*changed++
		case o == nil:
		case !listed:
			insertByID(s.Orders, *o, func(o pos.Order) int { return o.ID })
			*changed++
		case !eqOrder(cur, *o):
			s.Orders.UpdateKey(id, func(p *pos.Order) { *p = *o })
			*changed++
		}
	}
	for id := range d.Tickets {
		k, cur, listed := s.ticket(id)
		switch {
		case k < 0 && listed:
			s.Tickets.RemoveKey(id)
			*changed++
		case k < 0:
		case !listed:
			insertByID(s.Tickets, s.W.Tickets[k], func(t pos.Ticket) int { return t.ID })
			*changed++
		case !eqTicket(cur, s.W.Tickets[k]):
			t := s.W.Tickets[k]
			s.Tickets.UpdateKey(id, func(p *pos.Ticket) { *p = t })
			*changed++
		}
	}
	if d.Wait {
		st := rx.Reconcile(s.ctx, s.Wait, s.W.Wait)
		*changed += st.Updated + st.Inserted + st.Removed
	}
	if d.Res {
		st := rx.Reconcile(s.ctx, s.Res, s.openReservations())
		*changed += st.Updated + st.Inserted + st.Removed
	}
	return true
}

// ticket finds the world's ticket with the given ID, which is its index or -1,
// together with the row the list holds for it.
func (s *Store) ticket(id int) (idx int, cur pos.Ticket, listed bool) {
	idx = -1
	if k, ok := slices.BinarySearchFunc(s.W.Tickets, id, func(t pos.Ticket, id int) int { return cmp.Compare(t.ID, id) }); ok {
		idx = k
	}
	cur, listed = s.Tickets.Peek(id)
	return idx, cur, listed
}

// insertByID puts v into a list that is kept in ID order.
func insertByID[T any](l *rx.KeyedList[int, T], v T, id func(T) int) {
	n := l.PeekLen()
	lo, hi := 0, n
	for lo < hi {
		m := (lo + hi) / 2
		if x, _ := l.PeekAt(m); id(x) < id(v) {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo == n {
		l.Append(v)
		return
	}
	l.InsertAt(lo, v)
}

// CurrentRole is the signed-in role, tracked.
func (s *Store) CurrentRole(t *rx.Track) pos.Role { return pos.Role(s.RoleSig.Get(t)) }

// TableView is a table plus the figures the floor plan shows, so a change to
// an order repaints only its own tile.
type TableView struct {
	pos.Table
	Total   money.Amount
	Lines   int
	Pending int
}

// orderSummary returns the running subtotal, the number of items ordered and
// the number of lines still being prepared.
func orderSummary(o *pos.Order) (total money.Amount, lines, pending int) {
	for _, l := range o.Lines {
		if l.State == pos.LineVoid {
			continue
		}
		total += l.Value()
		lines += l.Qty
		if l.State == pos.LineFired {
			pending++
		}
	}
	return total, lines, pending
}

// IsSoldOut reports availability reactively.
func (s *Store) IsSoldOut(t *rx.Track, item string) bool {
	s.SoldOutRev.Get(t)
	return s.W.SoldOut[item]
}

// Can reports whether the current role may perform manager-only actions.
func (s *Store) Can(t *rx.Track, role pos.Role) bool {
	r := s.CurrentRole(t)
	return r == role || r == pos.Manager
}

// MoneyFn formats an amount in the restaurant currency and active locale.
func (s *Store) MoneyFn(get rx.Getter[money.Amount]) rx.Getter[string] {
	return func(t *rx.Track) string {
		_ = i18n.Locale(s.ctx)(t)
		cur := money.CurrencyByCode(s.Settings.Get(t).Currency)
		return isolate(i18n.FormatCurrency(s.ctx, cur.Code, cur.Major(get(t))))
	}
}

// Money formats one amount now.
func (s *Store) Money(a money.Amount) string {
	cur := money.CurrencyByCode(s.Settings.Peek().Currency)
	return isolate(i18n.FormatCurrency(s.ctx, cur.Code, cur.Major(a)))
}

// TodayRecords are the bills closed during this service.
func (s *Store) TodayRecords() []pos.Record { return s.W.Closed }

// isolate wraps an amount in left-to-right isolate marks so the number, the
// decimal point and the currency symbol keep their order inside right-to-left
// text. Digits are Latin in every language, so one amount reads the same
// everywhere.
func isolate(s string) string { return "\u2066" + s + "\u2069" }

// MoneyAt formats an amount inside a reactive read, so the text follows the
// language and the currency setting.
func (s *Store) MoneyAt(t *rx.Track, a money.Amount) string {
	_ = i18n.Locale(s.ctx)(t)
	cur := money.CurrencyByCode(s.Settings.Get(t).Currency)
	return isolate(i18n.FormatCurrency(s.ctx, cur.Code, cur.Major(a)))
}
