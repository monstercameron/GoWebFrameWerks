//go:build !js || !wasm

package restaurant

import (
	"context"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/sim"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/realtime"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

// testStore builds a Store on the given storage and tab hub, so two stores
// built on the same pair behave like two tabs of one browser.
func testStore(t testing.TB, st *storage.Storage, hub *realtime.BroadcastHub) *Store {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	ctx = storage.WithStorage(ctx, st)
	ctx = realtime.WithBroadcastHub(ctx, hub)
	s := NewStore(ctx)
	// The throttle would save from a timer goroutine; tests save explicitly.
	s.saveSoon = func() { s.persist.queued, s.persist.meta = true, true }
	return s
}

func newTabs(t testing.TB) (*storage.Storage, *realtime.BroadcastHub) {
	t.Helper()
	return storage.NewMemoryStorage(), realtime.NewBroadcastHub()
}

// scaleFloor replaces the store's world with an empty one of n tables, built
// from the demo floor plan repeated, and a fresh simulation at the given pace.
func scaleFloor(s *Store, n, pace int) {
	w := pos.NewWorld(s.Menu)
	base := append([]pos.Table(nil), w.Tables...)
	for i := len(w.Tables); i < n; i++ {
		t := base[i%len(base)]
		t.ID = i + 1
		t.Name += "-" + strconv.Itoa(i)
		w.Tables = append(w.Tables, t)
	}
	w.Tables = w.Tables[:n]
	s.W = w
	s.Sim = sim.New(seed)
	s.Sim.Pace = pace
	s.reconcileQuiet()
}

// step advances the service the way the loop does: a simulation step, a sync
// and a save. It returns the rows that changed.
func step(s *Store, secs int64) int {
	s.Sim.Step(s.W, secs)
	changed := s.sync()
	if s.touched {
		s.touched = false
		s.saveSoon()
	}
	return changed
}

// assertViewsMatch fails unless every projection equals what a full rebuild
// from the world would give.
func assertViewsMatch(t *testing.T, s *Store, where string) {
	t.Helper()
	tables, orders, tickets, res := s.views()
	check := func(name string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %s differ from a full sync:\n got  %v\n want %v", where, name, got, want)
		}
	}
	nonNil := func(v any) any {
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice && rv.Len() == 0 {
			return reflect.MakeSlice(rv.Type(), 0, 0).Interface()
		}
		return v
	}
	check("tables", nonNil(s.Tables.PeekAll()), nonNil(tables))
	check("orders", nonNil(s.Orders.PeekAll()), nonNil(orders))
	check("tickets", nonNil(s.Tickets.PeekAll()), nonNil(tickets))
	check("waitlist", nonNil(s.Wait.PeekAll()), nonNil(s.W.Wait))
	check("reservations", nonNil(s.Res.PeekAll()), nonNil(res))
	if got := s.Clock.Peek(); got != s.W.Now {
		t.Fatalf("%s: clock got %d, want %d", where, got, s.W.Now)
	}
}

// userOp performs one random action a person could take through the store.
func userOp(s *Store, rng *rand.Rand) {
	w := s.W
	orderIDs := make([]int, 0, len(w.Orders))
	for id := range w.Orders {
		orderIDs = append(orderIDs, id)
	}
	// Map order is random; sorting keeps the seeded run reproducible.
	slices.Sort(orderIDs)
	pickOrder := func() *pos.Order {
		if len(orderIDs) == 0 {
			return nil
		}
		return w.Orders[orderIDs[rng.IntN(len(orderIDs))]]
	}
	table := func() pos.Table { return w.Tables[rng.IntN(len(w.Tables))] }
	switch rng.IntN(15) {
	case 0, 1:
		if o := pickOrder(); o != nil {
			it := s.Menu.Items[rng.IntN(len(s.Menu.Items))]
			s.Undoable(o.ID, "add", func(w *pos.World) error { _, err := w.AddLine(o.ID, it.ID, 1, 0, nil, ""); return err })
		}
	case 2:
		if o := pickOrder(); o != nil {
			s.Undoable(o.ID, "send", func(w *pos.World) error { _, err := w.Send(o.ID); return err })
		}
	case 3:
		s.Undo()
	case 4:
		s.Redo()
	case 5:
		it := s.Menu.Items[rng.IntN(len(s.Menu.Items))]
		s.Do(func(w *pos.World) error { w.SetSoldOut(it.ID, rng.IntN(2) == 0); return nil })
	case 6:
		a, b := table(), table()
		s.Do(func(w *pos.World) error { return w.Move(a.ID, b.ID) })
	case 7:
		a, b := table(), table()
		s.Do(func(w *pos.World) error { return w.Merge(a.ID, b.ID) })
	case 8:
		a := table()
		s.Do(func(w *pos.World) error { return w.Split(a.ID) })
	case 9:
		s.Do(func(w *pos.World) error {
			_, err := w.AddWait("Guest"+strconv.Itoa(rng.IntN(99)), 1+rng.IntN(4), 10)
			return err
		})
	case 10:
		if len(w.Wait) > 0 {
			id := w.Wait[rng.IntN(len(w.Wait))].ID
			s.Do(func(w *pos.World) error { w.RemoveWait(id); return nil })
		}
	case 11:
		s.Do(func(w *pos.World) error {
			r, err := w.AddReservation("Booked", 2, w.Now+3600, "", "")
			if err == nil {
				_ = w.HoldTable(r.ID, table().ID)
			}
			return err
		})
	case 12:
		if o := pickOrder(); o != nil {
			s.Do(func(w *pos.World) error { return w.Reopen(o.ID, "test", pos.Manager) })
		}
	case 13:
		if o := pickOrder(); o != nil {
			for _, l := range o.Lines {
				if l.State == pos.LineReady {
					s.Do(func(w *pos.World) error { return w.Void(o.ID, l.ID, "test", pos.Manager) })
					break
				}
			}
		}
	case 14:
		t := table()
		s.Do(func(w *pos.World) error { return w.Dismiss(t.ID) })
	}
}

func TestIncrementalSyncMatchesFullSync(t *testing.T) {
	tests := []struct {
		name   string
		tables int
		pace   int
		rush   bool
		steps  int
	}{
		{"demo floor", 26, 1, false, 1500},
		{"demo floor in a rush", 26, 1, true, 1500},
		{"busy large floor", 120, 4, true, 1200},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t, storage.NewMemoryStorage(), realtime.NewBroadcastHub())
			scaleFloor(s, tc.tables, tc.pace)
			s.Sim.Rush = tc.rush
			s.sync()
			rng := rand.New(rand.NewPCG(7, uint64(tc.tables)))
			secs := []int64{5, 5, 5, 20, 60, 1}
			for i := 0; i < tc.steps; i++ {
				step(s, secs[i%len(secs)])
				assertViewsMatch(t, s, "after step "+strconv.Itoa(i))
				if i%7 == 0 {
					userOp(s, rng)
					assertViewsMatch(t, s, "after user action at step "+strconv.Itoa(i))
				}
			}
			if len(s.W.Closed) == 0 {
				t.Error("no bill closed, so the run did not exercise closing")
			}
			if len(s.Orders.PeekAll()) == 0 || len(s.Tickets.PeekAll()) == 0 {
				t.Error("no live orders or tickets at the end, so the run was too quiet to prove anything")
			}
		})
	}
}

func TestSyncTouchesOnlyWhatChanged(t *testing.T) {
	s := testStore(t, storage.NewMemoryStorage(), realtime.NewBroadcastHub())
	scaleFloor(s, 2600, 1)
	for range 40 {
		step(s, 60)
	}
	s.sync()
	if n := s.sync(); n != 0 || s.touched {
		t.Errorf("a sync with nothing marked changed %d rows and touched=%v, want 0 and false", n, s.touched)
	}
	w := s.W
	free := -1
	for i, tb := range w.Tables {
		if tb.Status == pos.Free {
			free = tb.ID
			_ = i
			break
		}
	}
	if free < 0 {
		t.Fatal("no free table")
	}
	s.Do(func(w *pos.World) error { _, err := w.Seat(free, 2, "s1", "Test"); return err })
	if s.W.Changes.All || !s.W.Changes.Empty() {
		t.Errorf("marks left after a sync: %+v", s.W.Changes)
	}
	assertViewsMatch(t, s, "after seating")
}

// diffServices names what differs between two stores' services, or returns
// the empty string when they hold the same service.
func diffServices(a, b *Store) string {
	x, y := a.W, b.W
	switch {
	case x.Now != y.Now:
		return "clock"
	case x.Next != y.Next:
		return "counters"
	case x.Rev != y.Rev:
		return "revision"
	case len(x.Tables) != len(y.Tables):
		return "table count"
	case len(x.Orders) != len(y.Orders):
		return "order count"
	case len(x.Tickets) != len(y.Tickets):
		return "ticket count"
	case len(x.Closed) != len(y.Closed):
		return "closed count"
	case len(a.Sim.Due) != len(b.Sim.Due):
		return "due times"
	}
	for i := range x.Tables {
		if x.Tables[i] != y.Tables[i] {
			return "table " + x.Tables[i].Name
		}
		if a.Sim.Plans[i] != b.Sim.Plans[i] {
			return "plan of table " + x.Tables[i].Name
		}
	}
	if a.Sim.Rng != b.Sim.Rng || a.Sim.Acc != b.Sim.Acc || a.Sim.NextArrive != b.Sim.NextArrive || a.Sim.Served != b.Sim.Served || a.Sim.Rush != b.Sim.Rush {
		return "simulation state"
	}
	if worldText(a) != worldText(b) {
		return "encoded text (orders, tickets, bills or settings)"
	}
	return ""
}

// TestUndoAfterMoveKeepsTableView checks that undoing an ordering change made
// before a Move leaves the order at its new table, so the next change to the
// order repaints the table that holds it.
func TestUndoAfterMoveKeepsTableView(t *testing.T) {
	s := testStore(t, storage.NewMemoryStorage(), realtime.NewBroadcastHub())
	var from, to pos.Table
	for _, tb := range s.W.Tables {
		if tb.Order != 0 && from.ID == 0 {
			from = tb
		}
	}
	for _, tb := range s.W.Tables {
		if tb.Status == pos.Free && tb.MergedInto == 0 && to.ID == 0 {
			to = tb
		}
	}
	if from.ID == 0 || to.ID == 0 {
		t.Fatal("the demo floor has no seated table or no free table")
	}
	oid, it := from.Order, s.Menu.Items[0]
	add := func(w *pos.World) error { _, err := w.AddLine(oid, it.ID, 1, 0, nil, ""); return err }
	if !s.Undoable(oid, "add", add) {
		t.Fatal("add refused")
	}
	if !s.Do(func(w *pos.World) error { return w.Move(from.ID, to.ID) }) {
		t.Fatal("move refused")
	}
	s.Undo()
	assertViewsMatch(t, s, "after undo")
	if !s.Do(add) {
		t.Fatal("second add refused")
	}
	assertViewsMatch(t, s, "after a change following the undo")
}
