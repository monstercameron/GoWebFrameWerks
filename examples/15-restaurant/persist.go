package restaurant

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/sim"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/wire"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// The service is saved as many small records, so a save costs what changed
// and not the size of the restaurant:
//
//	meta   the clock, settings, staff, waitlist, reservations, availability,
//	       refunds, ID counters and the simulation's own state. It is small
//	       and rewritten by every save.
//	s<k>   slot k: SlotSize consecutive tables with their live orders, kitchen
//	       tickets and simulation plans. Only slots that changed are rewritten.
//	c<n>   closed-bill archive segment n: ClosedSegment bills. A bill is
//	       written once, when it closes, and a full segment is never touched
//	       again; only the last, partial one is rewritten.
//
// The same changed records travel to the other tabs, which apply them without
// reading storage. The save before this layout was one record holding the whole
// state (legacyKey); it is read once and replaced.
//
// localStorage cannot write several keys atomically, so a tab that dies
// between two writes leaves a mixed save. Records are written closed bills
// first, slots next and meta last, and loading raises the ID counters to cover
// what it finds, so a mixed save never hands out an ID twice.
//
// Conflict rule: last writer wins, per record. A tab that receives a record
// replaces its copy of that record's tables, orders and tickets.

const (
	// persistVersion is the version of the record layout. Every record starts
	// with it, so a reader can recognise a layout it does not know.
	persistVersion = 3

	keyPrefix = "fw.restaurant.v3."
	metaKey   = keyPrefix + "meta"
	// legacyKey is the single-record save of versions before the split layout.
	legacyKey = "fw.restaurant.v2"

	// closedSegment is how many closed bills one archive record holds.
	closedSegment = 100
	// saveRetry is how long a save waits after the browser refused a write.
	saveRetry = 5 * time.Second
	// saveWarnEvery is how often the refusal is shown again while it lasts.
	saveWarnEvery = time.Minute
)

// ReturningCookie names the cookie a browser carries once it holds saved
// service state. The server uses it to choose between rendering the floor and
// sending the client shell.
const ReturningCookie = "fw_returning"

func slotKey(k int) string   { return keyPrefix + "s" + strconv.Itoa(k) }
func closedKey(n int) string { return keyPrefix + "c" + strconv.Itoa(n) }

type stringCodec struct{}

func (stringCodec) Encode(v string) ([]byte, error) { return []byte(v), nil }
func (stringCodec) Decode(b []byte) (string, error) { return string(b), nil }

// archive tracks the closed-bill log that is already in storage.
type archive struct {
	sealed int          // full segments written
	tail   []pos.Record // the partial segment after them
	lastID int          // ID of the last bill written
}

// persistState is what the saver still owes storage and the other tabs.
type persistState struct {
	slots  map[int]struct{}
	all    bool // every slot, after a new or migrated world
	meta   bool
	queued bool // a save is scheduled
	// legacy means the old single-record save is still in storage and goes
	// once the new layout is written.
	legacy bool
	arch   archive

	// wrote counts the bytes handed to storage, for diagnostics and benchmarks.
	wrote uint64

	failing  bool
	retryAt  time.Time
	warnedAt time.Time
	keys     map[string]*storage.StoredSignal[string]
	buf      wire.Writer
}

// note records which slots a consumer must write, from the marks a sync is
// about to consume.
func (p *persistState) note(c *pos.Changes) {
	if c.Empty() {
		return
	}
	p.meta = true
	if c.All {
		p.all = true
		return
	}
	if p.slots == nil {
		p.slots = map[int]struct{}{}
	}
	for i := range c.Tables {
		p.slots[pos.SlotOf(i)] = struct{}{}
	}
}

// pending reports whether anything is waiting to be saved.
func (p *persistState) pending(w *pos.World) bool {
	if p.all || p.meta || len(p.slots) > 0 {
		return true
	}
	n := len(w.Closed)
	return n > 0 && w.Closed[n-1].ID > p.arch.lastID
}

// signal returns the stored string behind a storage key.
func (s *Store) signal(key string) *storage.StoredSignal[string] {
	p := &s.persist
	if sig, ok := p.keys[key]; ok {
		return sig
	}
	if p.keys == nil {
		p.keys = map[string]*storage.StoredSignal[string]{}
	}
	sig := storage.LocalSignal(s.ctx, key, "")
	p.keys[key] = sig
	return sig
}

// write stores one record and reports whether the browser accepted it. A
// refused write leaves the record in memory only.
func (s *Store) write(key, val string) error {
	sig := s.signal(key)
	s.persist.wrote += uint64(len(val))
	sig.Set(val)
	return sig.Err(rx.Untracked())
}

// restore loads the saved service and opens the cross-tab channel.
func (s *Store) restore() {
	// The clock alone can repeat on a coarse timer, so random bits make the ID
	// unique among the tabs of one process as well.
	s.tab = strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.FormatUint(rand.Uint64(), 36)
	// Effect runs after mount and never on the server, which is where the
	// first visit's hydration is already done.
	rx.Effect(s.ctx, func(context.Context, *rx.Track) { markReturning() })
	if !s.loadSaved() {
		// A service that was never saved is written out in full by its first save.
		s.persist.all, s.persist.meta = true, true
	}
	bus := realtime.OpenTabBus(s.ctx, "fw.restaurant.sync", realtime.Codec[string](stringCodec{}))
	s.broadcast = func(raw string) { _ = bus.Send(raw) }
	bus.Subscribe(func(raw string) { s.applyRemote(raw) })
	throttled := rx.Throttle(s.ctx, 400*time.Millisecond, s.saveNow)
	s.saveSoon = func() {
		s.persist.queued, s.persist.meta = true, true
		throttled()
	}
	// A change made in the last throttle window must still survive a reload, so
	// a pending save is flushed when the page is hidden. A tab with nothing
	// pending writes nothing and cannot overwrite another tab's newer state.
	onPageHide(func() {
		if s.persist.queued {
			s.saveNow()
		}
	})
}

// encodeMeta writes the meta record body.
func (s *Store) encodeMeta(out *wire.Writer) {
	out.Int(persistVersion)
	// 1 when this tab plays the service, 2 when it follows another tab, so a
	// following tab that saves an edit does not stop the tab that is playing.
	mode := int64(0)
	if s.Running.Peek() {
		mode = 1
	} else if s.Following.Peek() {
		mode = 2
	}
	out.Int(mode)
	out.Int(int64(s.Speed.Peek()))
	out.Bool(s.Rush.Peek())
	s.W.EncodeMeta(out)
	s.Sim.EncodeMeta(out)
}

// runFlags are the simulation controls that travel with the meta record.
type runFlags struct {
	// mode is 1 when the saving tab plays the service, 2 when it follows one.
	mode  int
	speed int
	rush  bool
}

func decodeMeta(in *wire.Reader) (pos.Meta, *sim.Sim, runFlags, bool) {
	var f runFlags
	if in.Int() != persistVersion {
		return pos.Meta{}, nil, f, false
	}
	f.mode, f.speed, f.rush = int(in.Int()), int(in.Int()), in.Bool()
	m, err := pos.DecodeMeta(in)
	if err != nil {
		return m, nil, f, false
	}
	sm, err := sim.DecodeMeta(in)
	return m, sm, f, err == nil
}

// encodeSlot writes slot k with the simulation's part of it.
func (s *Store) encodeSlot(out *wire.Writer, k int, byOrder map[int][]int) {
	ids := s.W.EncodeSlot(out, k, byOrder)
	lo := k * pos.SlotSize
	s.Sim.EncodeSlot(out, lo, lo+pos.SlotSize, ids)
}

func decodeSlot(in *wire.Reader) (pos.Slot, sim.SlotState, error) {
	slot, err := pos.DecodeSlot(in)
	if err != nil {
		return slot, sim.SlotState{}, err
	}
	ids := make([]int, len(slot.Tickets))
	for i, t := range slot.Tickets {
		ids[i] = t.ID
	}
	st, err := sim.DecodeSlot(in, ids)
	return slot, st, err
}

// pendingClosed returns the closed bills that are not in the archive yet.
func (s *Store) pendingClosed() []pos.Record {
	c := s.W.Closed
	i := len(c)
	for i > 0 && c[i-1].ID > s.persist.arch.lastID {
		i--
	}
	return c[i:]
}

// flushClosed appends the given bills to the archive. It reports whether the
// browser accepted every write; what it did write is remembered either way.
func (s *Store) flushClosed(pend []pos.Record) error {
	if len(pend) == 0 {
		return nil
	}
	a := &s.persist.arch
	recs := append(slices.Clone(a.tail), pend...)
	for len(recs) > 0 {
		n := min(len(recs), closedSegment)
		s.persist.buf.Reset()
		s.persist.buf.Int(persistVersion)
		pos.EncodeRecords(&s.persist.buf, recs[:n])
		if err := s.write(closedKey(a.sealed), s.persist.buf.Text()); err != nil {
			return err
		}
		if n == closedSegment {
			a.sealed++
			a.tail = nil
		} else {
			a.tail = slices.Clone(recs[:n])
		}
		a.lastID = recs[n-1].ID
		recs = recs[n:]
	}
	return nil
}

// saveNow writes what changed since the last save to storage and sends it to
// the other tabs. It does nothing when nothing changed.
func (s *Store) saveNow() {
	p := &s.persist
	p.queued = false
	if !p.pending(s.W) {
		return
	}
	now := time.Now()
	if p.failing && now.Before(p.retryAt) {
		p.queued = true
		return
	}
	pend := s.pendingClosed()
	var msg wire.Writer
	msg.Str(s.tab)
	msg.Int(persistVersion)
	p.buf.Reset()
	s.encodeMeta(&p.buf)
	msg.Raw(p.buf.Bytes())
	meta := p.buf.Text()
	if p.all {
		p.all = false
		if p.slots == nil {
			p.slots = map[int]struct{}{}
		}
		for k := range pos.SlotCount(len(s.W.Tables)) {
			p.slots[k] = struct{}{}
		}
	}
	ks := make([]int, 0, len(p.slots))
	for k := range p.slots {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	msg.Len(len(ks))
	texts := make([]string, len(ks))
	byOrder := s.W.TicketsByOrder(ks)
	for i, k := range ks {
		p.buf.Reset()
		s.encodeSlot(&p.buf, k, byOrder)
		msg.Raw(p.buf.Bytes())
		texts[i] = p.buf.Text()
	}
	pos.EncodeRecords(&msg, pend)

	err := s.flushClosed(pend)
	for i, k := range ks {
		if err != nil {
			break
		}
		if err = s.write(slotKey(k), texts[i]); err == nil {
			delete(p.slots, k)
		}
	}
	if err == nil {
		err = s.write(metaKey, meta)
	}
	s.broadcast(msg.Text())
	if err != nil {
		p.queued, p.failing, p.retryAt = true, true, now.Add(saveRetry)
		s.saveFailed(err, now)
		return
	}
	p.meta = false
	if p.legacy {
		p.legacy = false
		s.signal(legacyKey).Remove()
	}
	if p.failing {
		p.failing = false
		s.SaveErr.Set("")
		s.Toasts.Dismiss("save-error")
		s.Toasts.Push(a11y.ToastItem{Title: i18n.T(s.ctx, "sync.save_ok"), Level: a11y.ToastSuccess})
	}
}

// saveFailed tells the user the browser refused a write. The service goes on
// in memory and in the other tabs, and the save is retried.
func (s *Store) saveFailed(err error, now time.Time) {
	kind := "blocked"
	if errors.Is(err, storage.ErrQuotaExceeded) {
		kind = "full"
	}
	s.SaveErr.Set(kind)
	p := &s.persist
	if now.Sub(p.warnedAt) < saveWarnEvery && !p.warnedAt.IsZero() {
		return
	}
	p.warnedAt = now
	s.Toasts.Push(a11y.ToastItem{ID: "save-error", Title: i18n.T(s.ctx, "sync.save_"+kind+"_title"),
		Message: i18n.T(s.ctx, "sync.save_"+kind+"_body"), Level: a11y.ToastError, Duration: -1})
}

// loadSaved restores the service from storage, reading the current layout or,
// failing that, the single-record save of older versions. It reports whether
// a service was loaded.
func (s *Store) loadSaved() bool {
	if raw := s.signal(metaKey).Peek(); raw != "" {
		return s.loadLayout(raw)
	}
	if raw := s.signal(legacyKey).Peek(); raw != "" {
		return s.loadLegacy(raw)
	}
	return false
}

// loadLayout reads the split layout: meta, every slot and the archive.
func (s *Store) loadLayout(raw string) bool {
	m, sm, flags, ok := decodeMeta(wire.NewReader(raw))
	if !ok {
		return false
	}
	w := pos.NewFloor(m.Tables)
	w.Menu = s.Menu
	w.ApplyMeta(m)
	sm.Plans = make([]sim.Plan, m.Tables)
	slots := make([]pos.Slot, 0, pos.SlotCount(m.Tables))
	states := make([]sim.SlotState, 0, cap(slots))
	for k := range cap(slots) {
		text := s.signal(slotKey(k)).Peek()
		if text == "" {
			return false
		}
		slot, st, err := decodeSlot(wire.NewReader(text))
		if err != nil || slot.K != k {
			return false
		}
		slots, states = append(slots, slot), append(states, st)
	}
	if w.ApplySlots(slots) != nil {
		return false
	}
	for i, slot := range slots {
		sm.ApplySlot(slot.K*pos.SlotSize, states[i])
	}
	w.Closed = dropRefunded(s.loadClosed(), m.Refunds)
	w.Next.Record = max(w.Next.Record, s.persist.arch.lastID)
	w.SettleCounters()
	s.adopt(w, sm, flags)
	return true
}

// dropRefunded removes the bills that were later refunded from the archive's
// records: the archive is append-only and keeps them.
func dropRefunded(recs []pos.Record, refunds []pos.Refund) []pos.Record {
	if len(refunds) == 0 {
		return recs
	}
	gone := make(map[int]struct{}, len(refunds))
	for _, r := range refunds {
		gone[r.Record.ID] = struct{}{}
	}
	return slices.DeleteFunc(recs, func(r pos.Record) bool { _, ok := gone[r.ID]; return ok })
}

// loadClosed reads the archive segments in order and remembers how far the
// archive goes. A segment that is missing or damaged ends it.
func (s *Store) loadClosed() []pos.Record {
	var all []pos.Record
	a := archive{}
	for n := 0; ; n++ {
		text := s.signal(closedKey(n)).Peek()
		if text == "" {
			break
		}
		in := wire.NewReader(text)
		if in.Int() != persistVersion {
			break
		}
		recs := pos.DecodeRecords(in)
		if in.Err() != nil {
			break
		}
		all = append(all, recs...)
		if len(recs) < closedSegment {
			a.tail = recs
			break
		}
		a.sealed = n + 1
	}
	if len(all) > 0 {
		a.lastID = all[len(all)-1].ID
	}
	s.persist.arch = a
	return all
}

// loadLegacy reads the single-record save of earlier versions. Its first save
// in the new layout writes everything, then removes the old record.
func (s *Store) loadLegacy(raw string) bool {
	in := wire.NewReader(raw)
	in.Str() // the tab that wrote it
	var f runFlags
	running, speed, rush := in.Bool(), int(in.Int()), in.Bool()
	f.speed, f.rush = speed, rush
	if running {
		f.mode = 1
	}
	w, err := pos.Decode(in)
	if err != nil {
		return false
	}
	sm, err := sim.Decode(in)
	if err != nil {
		return false
	}
	w.Menu = s.Menu
	slices.SortStableFunc(w.Tickets, func(a, b pos.Ticket) int { return a.ID - b.ID })
	w.SettleCounters()
	s.persist.all, s.persist.meta, s.persist.legacy = true, true, true
	s.adopt(w, sm, f)
	return true
}

// adopt makes a loaded service the current one.
func (s *Store) adopt(w *pos.World, sm *sim.Sim, f runFlags) {
	s.W, s.Sim = w, sm
	s.Speed.Set(max(f.speed, 1))
	s.Rush.Set(f.rush)
	// Another tab is playing the service: this one follows it.
	s.Running.Set(false)
	s.Following.Set(f.mode == 1)
	s.clearHistory()
}

// applyRemote applies the records another tab saved. It reports whether it
// used them. Only the tables, orders and tickets in the records are replaced,
// so everything else in this tab, including its undo history, stays unless
// one of the changed orders is one the history could still undo.
func (s *Store) applyRemote(raw string) bool {
	in := wire.NewReader(raw)
	if in.Str() == s.tab || in.Int() != persistVersion {
		return false
	}
	metaBytes := in.Raw()
	slotBytes := make([][]byte, in.Len())
	for i := range slotBytes {
		slotBytes[i] = in.Raw()
	}
	closed := pos.DecodeRecords(in)
	if in.Err() != nil {
		return false
	}
	m, sm, flags, ok := decodeMeta(wire.NewReaderBytes(metaBytes))
	if !ok {
		return false
	}
	if m.Tables != len(s.W.Tables) {
		// A different floor: take the whole saved service.
		if !s.loadSaved() {
			return false
		}
		s.reconcileQuiet()
		return true
	}
	slots := make([]pos.Slot, 0, len(slotBytes))
	states := make([]sim.SlotState, 0, len(slotBytes))
	for _, b := range slotBytes {
		slot, st, err := decodeSlot(wire.NewReaderBytes(b))
		if err != nil {
			return false
		}
		slots, states = append(slots, slot), append(states, st)
	}
	s.dropUnsafeHistory(slots)
	if s.W.ApplySlots(slots) != nil {
		return false
	}
	for i, slot := range slots {
		s.Sim.ApplySlot(slot.K*pos.SlotSize, states[i])
	}
	s.Sim.PruneDue(s.W)
	known := len(s.W.Refunds)
	s.W.ApplyMeta(m)
	s.Sim.ApplyMeta(sm)
	s.applyClosed(closed, known)
	s.Speed.Set(max(flags.speed, 1))
	s.Rush.Set(flags.rush)
	switch {
	case flags.mode == 1:
		s.Running.Set(false)
		s.Following.Set(true)
	case flags.mode == 0 && s.Following.Peek():
		s.Following.Set(false)
	}
	s.reconcileQuiet()
	return true
}

// applyClosed appends the bills another tab closed and removes the ones it
// refunded. known is how many refunds this tab already had.
func (s *Store) applyClosed(closed []pos.Record, known int) {
	w := s.W
	last := 0
	if n := len(w.Closed); n > 0 {
		last = w.Closed[n-1].ID
	}
	for _, r := range closed {
		if r.ID > last {
			w.Closed = append(w.Closed, r)
			last = r.ID
		}
	}
	if len(w.Refunds) > known {
		w.Closed = dropRefunded(w.Closed, w.Refunds[known:])
	}
}

// dropUnsafeHistory clears the undo history when a record from another tab
// replaces an order the history could still change back. An undo would
// otherwise write the old copy of the order over the other tab's work.
func (s *Store) dropUnsafeHistory(slots []pos.Slot) {
	if len(s.undoOrders) == 0 {
		return
	}
	hit := func(id int) bool { _, ok := s.undoOrders[id]; return ok }
	for _, slot := range slots {
		for j := range slot.Tables {
			if i := slot.K*pos.SlotSize + j; i < len(s.W.Tables) && hit(s.W.Tables[i].Order) {
				s.clearHistory()
				return
			}
		}
		for _, o := range slot.Orders {
			if hit(o.ID) {
				s.clearHistory()
				return
			}
		}
	}
}
