package report

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/sim"
)

func TestAggregateReconcilesToTheCent(t *testing.T) {
	for _, inclusive := range []bool{false, true} {
		s := pos.DefaultSettings()
		s.TaxInclusive = inclusive
		recs := sim.History(11, 4000, menu.Default(), s)
		sum := Aggregate(recs, 0, 0)
		if sum.Bills != 4000 {
			t.Fatalf("got %d bills, want 4000", sum.Bills)
		}
		if d := sum.Difference(); d != 0 {
			t.Errorf("inclusive=%v: got difference %v, want 0", inclusive, d)
		}
		var cat int64
		for _, c := range sum.Cat {
			cat += int64(c)
		}
		if cat != int64(sum.Items) {
			t.Errorf("categories sum to %v, want %v", cat, sum.Items)
		}
		var hour int64
		for _, h := range sum.Hour {
			hour += int64(h)
		}
		if hour != int64(sum.Total) {
			t.Errorf("hours sum to %v, want %v", hour, sum.Total)
		}
	}
}

func TestAggregateRangeAndRefunds(t *testing.T) {
	recs := []pos.Record{{ID: 1, Time: 100, Total: 10, NetExTax: 10, Cash: 10}, {ID: 2, Time: 200, Total: 20, NetExTax: 20, Card: 20}, {ID: 3, Time: 300, Total: 30, Refunded: true}}
	if got := Aggregate(recs, 150, 0); got.Bills != 1 || got.Total != 20 {
		t.Errorf("got %d bills total %v, want 1 and 20", got.Bills, got.Total)
	}
	if got := Aggregate(recs, 0, 200); got.Bills != 1 || got.Total != 10 {
		t.Errorf("got %d bills total %v, want 1 and 10", got.Bills, got.Total)
	}
	if got := Aggregate(recs, 0, 0); got.Bills != 2 {
		t.Errorf("refunded bills must be excluded: got %d, want 2", got.Bills)
	}
}

func TestApplyFiltersAndSorts(t *testing.T) {
	recs := sim.History(2, 600, menu.Default(), pos.DefaultSettings())
	tests := []struct {
		name  string
		q     Query
		check func(r pos.Record) bool
	}{
		{"server", Query{Server: "s2"}, func(r pos.Record) bool { return r.Server == "s2" }},
		{"cash only", Query{Tender: "cash"}, func(r pos.Record) bool { return r.Cash > 0 }},
		{"table text", Query{Text: "d1"}, func(r pos.Record) bool {
			return strings.Contains(strings.ToLower(r.Table), "d1")
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Apply(recs, tc.q)
			if len(got) == 0 {
				t.Fatal("no results")
			}
			for _, r := range got {
				if !tc.check(r) {
					t.Fatalf("record %+v should not match", r)
				}
			}
		})
	}
	desc := Apply(recs, Query{Sort: ByTotal, Desc: true})
	for i := 1; i < len(desc); i++ {
		if desc[i].Total > desc[i-1].Total {
			t.Fatal("not sorted by total descending")
		}
	}
	if got := Apply(recs, Query{Text: "zzz"}); len(got) != 0 {
		t.Errorf("got %d results for nonsense, want 0", len(got))
	}
}
