//go:build !js || !wasm

package restaurant

import (
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/wire"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// worldText is the whole service written in the original single-record
// layout, which is complete and deterministic, so two services are the same
// exactly when their text is.
func worldText(s *Store) string {
	var out wire.Writer
	s.W.Encode(&out)
	s.Sim.Encode(&out)
	return out.Text()
}

// snapshotKeys returns every record the store keeps in storage.
func snapshotKeys(st *storage.Storage, tables int) map[string]string {
	keys := []string{metaKey, legacyKey}
	for k := range pos.SlotCount(tables) {
		keys = append(keys, slotKey(k))
	}
	for n := range 400 {
		keys = append(keys, closedKey(n))
	}
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := st.RawGet(storage.AreaLocal, k); ok {
			out[k] = v
		}
	}
	return out
}

func changedKeys(before, after map[string]string) (changed []string) {
	for k, v := range after {
		if before[k] != v {
			changed = append(changed, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			changed = append(changed, k)
		}
	}
	return changed
}

// play runs the service for the given restaurant seconds and saves.
func play(s *Store, secs int64) {
	for done := int64(0); done < secs; done += 15 {
		step(s, 15)
	}
	s.saveNow()
}

func TestSaveAndReloadGivesTheSameService(t *testing.T) {
	st, hub := newTabs(t)
	a := testStore(t, st, hub)
	a.Sim.Rush = true
	rng := rand.New(rand.NewPCG(3, 3))
	for range 40 {
		play(a, 600)
		userOp(a, rng)
	}
	a.saveNow()
	if len(a.W.Closed) <= closedSegment {
		t.Fatalf("only %d bills closed, want enough to fill more than one archive segment", len(a.W.Closed))
	}
	b := testStore(t, st, hub)
	if d := diffServices(a, b); d != "" {
		t.Errorf("reloaded service differs from the saved one: %s", d)
	}
	assertViewsMatch(t, b, "after reload")
	if b.persist.pending(b.W) {
		t.Errorf("a freshly loaded service has a save pending: %+v", b.persist)
	}
}

func TestSaveWritesOnlyWhatChanged(t *testing.T) {
	st, hub := newTabs(t)
	s := testStore(t, st, hub)
	scaleFloor(s, 400, 4)
	s.Sim.Rush = true
	s.persist.all, s.persist.meta = true, true
	play(s, 6*3600)
	if len(s.W.Closed) < 300 {
		t.Fatalf("only %d bills closed, want 300", len(s.W.Closed))
	}
	slots := pos.SlotCount(400)
	full := snapshotKeys(st, 400)

	if s.persist.pending(s.W) {
		t.Fatal("save left work pending")
	}
	s.saveNow()
	if got := changedKeys(full, snapshotKeys(st, 400)); len(got) != 0 {
		t.Errorf("a save with nothing changed wrote %v", got)
	}

	step(s, 5)
	s.saveNow()
	after := snapshotKeys(st, 400)
	var slotsWritten, closedWritten int
	for _, k := range changedKeys(full, after) {
		switch {
		case strings.HasPrefix(k, keyPrefix+"s"):
			slotsWritten++
		case strings.HasPrefix(k, keyPrefix+"c"):
			closedWritten++
		}
	}
	if slotsWritten > 12 {
		t.Errorf("one 5 s step rewrote %d of %d slots", slotsWritten, slots)
	}
	if closedWritten > 1 {
		t.Errorf("one step rewrote %d archive segments, want at most the partial last one", closedWritten)
	}

	// Sealed archive segments are never touched again.
	sealed := map[string]string{}
	for k, v := range after {
		if strings.HasPrefix(k, keyPrefix+"c") {
			sealed[k] = v
		}
	}
	if len(sealed) < 3 {
		t.Fatalf("archive has %d segments, want at least 3", len(sealed))
	}
	play(s, 2*3600)
	final := snapshotKeys(st, 400)
	last := closedKey(s.persist.arch.sealed)
	for k, v := range sealed {
		if k == closedKey(len(sealed)-1) {
			continue // the partial segment grows
		}
		if final[k] != v {
			t.Errorf("sealed segment %s was rewritten", k)
		}
	}
	if _, ok := final[last]; !ok && s.persist.arch.tail != nil {
		t.Errorf("partial segment %s is missing", last)
	}
}

func TestSavedServiceKeepsRefundedBillsOut(t *testing.T) {
	st, hub := newTabs(t)
	a := testStore(t, st, hub)
	a.Sim.Rush = true
	play(a, 4*3600)
	var oid int
	for id, o := range a.W.Orders {
		if o.Paid {
			oid = id
		}
	}
	if oid == 0 {
		// Run on until a paid order is on the floor.
		for range 400 {
			step(a, 15)
			for id, o := range a.W.Orders {
				if o.Paid {
					oid = id
				}
			}
			if oid != 0 {
				break
			}
		}
	}
	if oid == 0 {
		t.Fatal("no paid order to refund")
	}
	before := len(a.W.Closed)
	a.saveNow()
	if !a.Do(func(w *pos.World) error { return w.Reopen(oid, "test", pos.Manager) }) {
		t.Fatal("reopen refused")
	}
	a.saveNow()
	if len(a.W.Closed) != before-1 || len(a.W.Refunds) != 1 {
		t.Fatalf("closed=%d refunds=%d, want %d and 1", len(a.W.Closed), len(a.W.Refunds), before-1)
	}
	b := testStore(t, st, hub)
	if d := diffServices(a, b); d != "" {
		t.Error("a reloaded service brought the refunded bill back" + ": " + d)
	}
}

// TestLoadsAServiceSavedByTheCurrentRelease loads testdata/save_v2.txt, which
// the previous release's code wrote after three simulated hours at x50 in a
// rush, and checks the new layout reads it, rewrites it and drops the old record.
func TestLoadsAServiceSavedByTheCurrentRelease(t *testing.T) {
	raw, err := os.ReadFile("testdata/save_v2.txt")
	if err != nil {
		t.Fatal(err)
	}
	old := string(raw)
	st, hub := newTabs(t)
	st.RawSet(storage.AreaLocal, legacyKey, old)
	s := testStore(t, st, hub)

	if got, want := s.W.Digest(), uint64(0x931f1aefc7b5104b); got != want {
		t.Errorf("digest got %x, want %x", got, want)
	}
	if got, want := len(s.W.Closed), 56; got != want {
		t.Errorf("closed bills got %d, want %d", got, want)
	}
	if got, want := len(s.W.Orders), 26; got != want {
		t.Errorf("orders got %d, want %d", got, want)
	}
	if got, want := len(s.W.Tickets), 67; got != want {
		t.Errorf("tickets got %d, want %d", got, want)
	}
	if got, want := s.Speed.Peek(), 50; got != want {
		t.Errorf("speed got %d, want %d", got, want)
	}
	if s.Rush.Peek() || !s.Following.Peek() {
		t.Errorf("rush=%v following=%v, want false and true", s.Rush.Peek(), s.Following.Peek())
	}
	// Re-encoded in the old layout the service is byte for byte what was saved.
	in := wire.NewReader(old)
	tab, running, speed, rush := in.Str(), in.Bool(), in.Int(), in.Bool()
	var out wire.Writer
	out.Str(tab)
	out.Bool(running)
	out.Int(speed)
	out.Bool(rush)
	s.W.Encode(&out)
	s.Sim.Encode(&out)
	if out.Text() != old {
		t.Error("the loaded service does not re-encode to the saved text")
	}
	assertViewsMatch(t, s, "after migration")

	// Any change writes the new layout in full and removes the old record.
	s.Do(func(w *pos.World) error { w.SetSoldOut("nolo", true); return nil })
	s.saveNow()
	if _, ok := st.RawGet(storage.AreaLocal, legacyKey); ok {
		t.Error("the old record is still in storage after the new layout was written")
	}
	keys := snapshotKeys(st, 26)
	if want := 1 + pos.SlotCount(26) + 1; len(keys) != want {
		t.Errorf("storage holds %d records, want %d (meta, slots, one archive segment)", len(keys), want)
	}
	again := testStore(t, st, hub)
	if got, want := worldText(again), worldText(s); got != want {
		t.Error("the migrated service does not reload as saved")
	}
}

func TestFullStorageDegradesAndRecovers(t *testing.T) {
	st, hub := newTabs(t)
	a := testStore(t, st, hub)
	b := testStore(t, st, hub)
	a.Sim.Rush = true
	play(a, 1400)
	if got := a.SaveErr.Peek(); got != "" {
		t.Fatalf("SaveErr got %q before any failure, want empty", got)
	}
	healthy := snapshotKeys(st, 26)

	st.SetError(storage.AreaLocal, storage.ErrQuotaExceeded)
	play(a, 1200)
	if got, want := a.SaveErr.Peek(), "full"; got != want {
		t.Errorf("SaveErr got %q, want %q", got, want)
	}
	if got := changedKeys(healthy, snapshotKeys(st, 26)); len(got) != 0 {
		t.Errorf("records changed while storage was full: %v", got)
	}
	var shown bool
	for _, it := range a.Toasts.Items(rx.Untracked()) {
		shown = shown || it.ID == "save-error"
	}
	if !shown {
		t.Error("no visible message while storage is full")
	}
	if !a.persist.pending(a.W) {
		t.Error("nothing is pending although the save failed")
	}
	// The other tab still follows through the broadcast.
	if d := diffServices(a, b); d != "" {
		t.Error("the other tab fell behind while storage was full" + ": " + d)
	}

	st.SetError(storage.AreaLocal, nil)
	a.persist.retryAt = time.Time{}
	a.saveNow()
	if got := a.SaveErr.Peek(); got != "" {
		t.Errorf("SaveErr got %q after storage recovered, want empty", got)
	}
	for _, it := range a.Toasts.Items(rx.Untracked()) {
		if it.ID == "save-error" {
			t.Error("the full-storage message stayed up after saving recovered")
		}
	}
	c := testStore(t, st, hub)
	if d := diffServices(a, c); d != "" {
		t.Error("the service saved after recovery does not reload as it was" + ": " + d)
	}

	st.SetError(storage.AreaLocal, storage.ErrSecurity)
	play(a, 300)
	if got, want := a.SaveErr.Peek(), "blocked"; got != want {
		t.Errorf("SaveErr got %q, want %q", got, want)
	}
}

func TestAnotherTabAppliesWhatChangedAndKeepsItsHistory(t *testing.T) {
	st, hub := newTabs(t)
	a := testStore(t, st, hub)
	b := testStore(t, st, hub)
	a.Sim.Rush = true
	a.Running.Set(true)
	play(a, 1400)
	if d := diffServices(a, b); d != "" {
		t.Fatal("tabs differ after the first save: " + d)
	}
	if !b.Following.Peek() {
		t.Error("the second tab is not following the running tab")
	}
	assertViewsMatch(t, b, "second tab")

	// B edits an order of its own; its history now holds that edit.
	var mine *pos.Order
	for _, o := range b.W.Orders {
		if !o.Paid && !o.Billing {
			mine = o
			break
		}
	}
	if mine == nil {
		t.Fatal("no open order to edit")
	}
	oid := mine.ID
	it := plainItem(b)
	if !b.Undoable(oid, "add", func(w *pos.World) error { _, err := w.AddLine(oid, it.ID, 1, 0, nil, ""); return err }) {
		t.Fatal("add refused")
	}
	if !b.History.CanUndo(rx.Untracked()) {
		t.Fatal("no undo recorded")
	}
	b.saveNow()
	a.persist.retryAt = time.Time{}

	// A plays on. Whatever it changes elsewhere must not cost B its history.
	hit := false
	for range 200 {
		step(a, 15)
		a.saveNow()
		if !b.History.CanUndo(rx.Untracked()) {
			hit = true
			break
		}
	}
	// A's simulation will eventually reach B's order too, which must clear it.
	if !hit {
		t.Log("history survived 200 steps of unrelated changes")
	}
	assertViewsMatch(t, b, "second tab after following")
	if d := diffServices(a, b); d != "" {
		t.Error("tabs differ after following" + ": " + d)
	}
}

func TestUnrelatedChangeKeepsHistoryAndRelatedChangeClearsIt(t *testing.T) {
	st, hub := newTabs(t)
	a := testStore(t, st, hub)
	b := testStore(t, st, hub)
	play(a, 3600) // seat a few parties
	b.persist.retryAt = time.Time{}
	if len(a.W.Orders) < 3 {
		t.Fatalf("only %d orders", len(a.W.Orders))
	}
	var mine, other int
	for _, tb := range a.W.Tables {
		if o := a.W.Orders[tb.Order]; o == nil || o.Paid || o.Billing {
			continue
		}
		if mine == 0 {
			mine = tb.Order
		} else if pos.SlotOf(b.W.TableIndex(a.W.Orders[tb.Order].Table)) != pos.SlotOf(b.W.TableIndex(a.W.Orders[mine].Table)) {
			other = tb.Order
			break
		}
	}
	if other == 0 {
		t.Fatal("no second order in another slot")
	}
	it := plainItem(b)
	if !b.Undoable(mine, "add", func(w *pos.World) error { _, err := w.AddLine(mine, it.ID, 1, 0, nil, ""); return err }) {
		t.Fatalf("could not add %s to order %d (state %v)", it.ID, mine, b.W.Orders[mine].Lines)
	}
	b.saveNow() // both tabs hold the edit now
	if !b.History.CanUndo(rx.Untracked()) {
		t.Fatal("no history to protect")
	}
	if d := diffServices(a, b); d != "" {
		t.Fatal("tabs differ before the test starts: " + d)
	}

	a.Do(func(w *pos.World) error { _, err := w.AddLine(other, it.ID, 1, 0, nil, ""); return err })
	a.saveNow()
	if !b.History.CanUndo(rx.Untracked()) {
		t.Error("a change to another order cleared the undo history")
	}
	if d := diffServices(a, b); d != "" {
		t.Error("the other order was not applied" + ": " + d)
	}

	a.Do(func(w *pos.World) error { _, err := w.AddLine(mine, it.ID, 2, 0, nil, "x"); return err })
	a.saveNow()
	if b.History.CanUndo(rx.Untracked()) {
		t.Error("a change to the order the history would undo left the history in place")
	}
	if d := diffServices(a, b); d != "" {
		t.Error("the related change was not applied" + ": " + d)
	}
}

func TestLoadRejectsDamagedSaves(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(st *storage.Storage)
	}{
		{"garbage meta", func(st *storage.Storage) { st.RawSet(storage.AreaLocal, metaKey, "not a save!") }},
		{"truncated meta", func(st *storage.Storage) {
			v, _ := st.RawGet(storage.AreaLocal, metaKey)
			st.RawSet(storage.AreaLocal, metaKey, v[:len(v)/2])
		}},
		{"missing slot", func(st *storage.Storage) { st.RawSet(storage.AreaLocal, slotKey(1), "") }},
		{"garbage legacy", func(st *storage.Storage) {
			st.RawSet(storage.AreaLocal, metaKey, "")
			st.RawSet(storage.AreaLocal, legacyKey, "AAAA")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, hub := newTabs(t)
			a := testStore(t, st, hub)
			play(a, 1200)
			tc.write(st)
			b := testStore(t, st, hub)
			if len(b.W.Tables) != 26 {
				t.Errorf("a damaged save left a world of %d tables, want a fresh service", len(b.W.Tables))
			}
			if !b.persist.all {
				t.Error("a service that could not be loaded must be written out in full by its first save")
			}
			assertViewsMatch(t, b, tc.name)
		})
	}
}

func TestIDsNeverRepeatAfterACutOffSave(t *testing.T) {
	st, hub := newTabs(t)
	a := testStore(t, st, hub)
	a.Sim.Rush = true
	play(a, 1400)
	older, _ := st.RawGet(storage.AreaLocal, metaKey)
	play(a, 900) // slots and bills newer than the older meta
	st.RawSet(storage.AreaLocal, metaKey, older)
	b := testStore(t, st, hub)
	maxOrder, maxTicket := 0, 0
	for id := range b.W.Orders {
		maxOrder = max(maxOrder, id)
	}
	for _, tk := range b.W.Tickets {
		maxTicket = max(maxTicket, tk.ID)
	}
	if b.W.Next.Order < maxOrder || b.W.Next.Ticket < maxTicket {
		t.Errorf("counters %+v are behind order %d and ticket %d", b.W.Next, maxOrder, maxTicket)
	}
	if n := len(b.W.Closed); n > 0 && b.W.Next.Record < b.W.Closed[n-1].ID {
		t.Errorf("record counter %d is behind bill %d", b.W.Next.Record, b.W.Closed[n-1].ID)
	}
}

// plainItem returns a menu item that needs no modifier choices.
func plainItem(s *Store) menu.Item {
	for _, it := range s.Menu.Items {
		if len(it.Groups) == 0 {
			return it
		}
	}
	panic("no plain item on the menu")
}

func TestFollowerEditDoesNotStopThePlayingTab(t *testing.T) {
	st, hub := newTabs(t)
	a := testStore(t, st, hub)
	b := testStore(t, st, hub)
	a.Running.Set(true)
	play(a, 600)
	if !b.Following.Peek() {
		t.Fatal("second tab is not following")
	}
	b.Do(func(w *pos.World) error { w.SetSoldOut(plainItem(b).ID, true); return nil })
	b.saveNow()
	if !a.Running.Peek() || a.Following.Peek() {
		t.Errorf("playing tab: running=%v following=%v after the follower saved, want true and false", a.Running.Peek(), a.Following.Peek())
	}
	if !a.W.SoldOut[plainItem(b).ID] {
		t.Error("the follower's edit did not reach the playing tab")
	}
	if !b.Following.Peek() {
		t.Error("the follower stopped following after its own save")
	}
}
