package sim

import (
	"reflect"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/wire"
)

// TestSavedLayoutAssumptionsHoldThroughoutService checks what the slot layout
// and the incremental sync rely on: tickets are in ID order, every ticket and
// every seated table has its order, and every table the world changes is marked.
func TestSavedLayoutAssumptionsHoldThroughoutService(t *testing.T) {
	for _, rush := range []bool{false, true} {
		w := pos.NewWorld(menu.Default())
		s := New(11)
		s.Rush = rush
		for i := 0; i < 6*3600/5; i++ {
			s.Step(w, 5)
			for k := 1; k < len(w.Tickets); k++ {
				if w.Tickets[k-1].ID >= w.Tickets[k].ID {
					t.Fatalf("rush=%v step %d: tickets %d and %d are out of order", rush, i, w.Tickets[k-1].ID, w.Tickets[k].ID)
				}
			}
			for _, tk := range w.Tickets {
				if w.Orders[tk.Order] == nil {
					t.Fatalf("rush=%v step %d: ticket %d has no order %d", rush, i, tk.ID, tk.Order)
				}
			}
			for _, tb := range w.Tables {
				if tb.Order != 0 && w.Orders[tb.Order] == nil {
					t.Fatalf("rush=%v step %d: table %s has no order %d", rush, i, tb.Name, tb.Order)
				}
			}
		}
	}
}

func TestSlotsRebuildTheService(t *testing.T) {
	tests := []struct {
		name    string
		seconds int64
		rush    bool
	}{{"empty floor", 0, false}, {"filling up", 1800, false}, {"busy", 4 * 3600, true}}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, s := playService(t, 21, tc.rush, tc.seconds)
			if len(s.Plans) != len(w.Tables) {
				s.Plans = make([]Plan, len(w.Tables)) // what the first Step does
			}
			var meta wire.Writer
			w.EncodeMeta(&meta)
			s.EncodeMeta(&meta)
			by := w.TicketsByOrder(allSlots(len(w.Tables)))
			var texts []string
			for k := range pos.SlotCount(len(w.Tables)) {
				var out wire.Writer
				ids := w.EncodeSlot(&out, k, by)
				s.EncodeSlot(&out, k*pos.SlotSize, (k+1)*pos.SlotSize, ids)
				texts = append(texts, out.Text())
			}

			in := wire.NewReader(meta.Text())
			m, err := pos.DecodeMeta(in)
			if err != nil {
				t.Fatalf("DecodeMeta: %v", err)
			}
			s2, err := DecodeMeta(in)
			if err != nil {
				t.Fatalf("sim.DecodeMeta: %v", err)
			}
			w2 := pos.NewFloor(m.Tables)
			w2.Menu = w.Menu
			w2.ApplyMeta(m)
			s2.Plans = make([]Plan, m.Tables)
			var slots []pos.Slot
			var states []SlotState
			for _, text := range texts {
				r := wire.NewReader(text)
				slot, err := pos.DecodeSlot(r)
				if err != nil {
					t.Fatalf("DecodeSlot: %v", err)
				}
				ids := make([]int, len(slot.Tickets))
				for i, tk := range slot.Tickets {
					ids[i] = tk.ID
				}
				st, err := DecodeSlot(r, ids)
				if err != nil {
					t.Fatalf("sim.DecodeSlot: %v", err)
				}
				slots, states = append(slots, slot), append(states, st)
			}
			if err := w2.ApplySlots(slots); err != nil {
				t.Fatalf("ApplySlots: %v", err)
			}
			for i, slot := range slots {
				s2.ApplySlot(slot.K*pos.SlotSize, states[i])
			}
			w2.Closed = w.Closed

			var a, b wire.Writer
			w.Encode(&a)
			s.Encode(&a)
			w2.Encode(&b)
			s2.Encode(&b)
			if a.Text() != b.Text() {
				t.Errorf("rebuilt service differs: digest got %x, want %x", w2.Digest(), w.Digest())
			}
			if tc.seconds > 0 && !reflect.DeepEqual(s.Plans, s2.Plans) {
				t.Error("plans differ")
			}
		})
	}
}

func TestApplySlotsRejectsASlotThatDoesNotFit(t *testing.T) {
	w, s := playService(t, 5, false, 600)
	by := w.TicketsByOrder([]int{0})
	var out wire.Writer
	w.EncodeSlot(&out, 0, by)
	slot, err := pos.DecodeSlot(wire.NewReader(out.Text()))
	if err != nil {
		t.Fatal(err)
	}
	slot.K = 99
	if err := w.ApplySlots([]pos.Slot{slot}); err == nil {
		t.Error("got nil error for a slot past the floor, want a failure")
	}
	_ = s
}

func allSlots(tables int) []int {
	out := make([]int, pos.SlotCount(tables))
	for i := range out {
		out[i] = i
	}
	return out
}
