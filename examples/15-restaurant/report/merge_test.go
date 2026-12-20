package report

import (
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/sim"
)

// TestMergeEqualsApply guards that ordering each chunk alone and merging gives exactly the list
// Apply gives for all the records, for every sort column, both directions and filters.
func TestMergeEqualsApply(t *testing.T) {
	recs := sim.History(5, 1200, menu.Default(), pos.DefaultSettings())
	cols := []Column{ByID, ByTime, ByTable, ByServer, ByCovers, ByTotal, ByTip}
	for _, col := range cols {
		for _, desc := range []bool{false, true} {
			for _, tender := range []string{"", "cash"} {
				q := Query{Sort: col, Desc: desc, Tender: tender, Text: "b"}
				var got []pos.Record
				for from := 0; from < len(recs); from += 300 {
					got = Merge(got, Apply(recs[from:from+300], q), q)
				}
				if want := Apply(recs, q); !slices.Equal(got, want) {
					t.Errorf("sort %v desc=%v tender=%q: merged list differs from Apply (%d vs %d records)", col, desc, tender, len(got), len(want))
				}
			}
		}
	}
	t.Run("empty sides", func(t *testing.T) {
		q := Query{Sort: ByTime}
		a := Apply(recs[:10], q)
		if got := Merge(a, nil, q); !slices.Equal(got, a) {
			t.Error("Merge(a, nil) changed a")
		}
		if got := Merge(nil, a, q); !slices.Equal(got, a) {
			t.Error("Merge(nil, a) changed a")
		}
	})
}
