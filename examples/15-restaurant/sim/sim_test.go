package sim

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
)

func playService(t *testing.T, seed uint64, rush bool, seconds int64) (*pos.World, *Sim) {
	t.Helper()
	w := pos.NewWorld(menu.Default())
	s := New(seed)
	s.Rush = rush
	for done := int64(0); done < seconds; done += 60 {
		s.Step(w, 60)
	}
	return w, s
}

func TestSameSeedPlaysTheSameEvening(t *testing.T) {
	tests := []struct {
		name string
		seed uint64
		rush bool
	}{{"seed 1", 1, false}, {"seed 42", 42, false}, {"rush hour", 7, true}}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := playService(t, tc.seed, tc.rush, 4*3600)
			b, _ := playService(t, tc.seed, tc.rush, 4*3600)
			if a.Digest() != b.Digest() {
				t.Errorf("digests differ: got %x, want %x", b.Digest(), a.Digest())
			}
			if len(a.Closed) == 0 {
				t.Error("no bills closed in four hours")
			}
		})
	}
	x, _ := playService(t, 1, false, 4*3600)
	y, _ := playService(t, 2, false, 4*3600)
	if x.Digest() == y.Digest() {
		t.Error("different seeds should play different evenings")
	}
}

func TestStepSizeDoesNotChangeTheEvening(t *testing.T) {
	a, _ := playService(t, 9, false, 2*3600)
	w := pos.NewWorld(menu.Default())
	s := New(9)
	for i := 0; i < 2*3600/5; i++ {
		s.Step(w, 5)
	}
	if a.Digest() != w.Digest() {
		t.Errorf("got %x, want %x", w.Digest(), a.Digest())
	}
}

func TestEveryClosedBillReconciles(t *testing.T) {
	w, _ := playService(t, 3, true, 5*3600)
	if len(w.Closed) < 20 {
		t.Fatalf("got %d closed bills, want at least 20", len(w.Closed))
	}
	for _, r := range w.Closed {
		if !r.Consistent() {
			t.Fatalf("record %+v does not reconcile", r)
		}
	}
}

func TestHistoryIsDeterministicAndConsistent(t *testing.T) {
	m := menu.Default()
	s := pos.DefaultSettings()
	a, b := History(5, 10000, m, s), History(5, 10000, m, s)
	if len(a) != 10000 {
		t.Fatalf("got %d records, want 10000", len(a))
	}
	for i := range a {
		if a[i].Total != b[i].Total || a[i].Time != b[i].Time {
			t.Fatalf("record %d differs between runs", i)
		}
		if !a[i].Consistent() {
			t.Fatalf("record %+v does not reconcile", a[i])
		}
		if i > 0 && a[i].Time < a[i-1].Time {
			t.Fatal("history is not sorted by time")
		}
	}
	s.TaxInclusive = true
	for _, r := range History(5, 500, m, s) {
		if !r.Consistent() {
			t.Fatalf("inclusive record %+v does not reconcile", r)
		}
	}
}

func TestRandWeightedAndRange(t *testing.T) {
	r := &Rand{S: 1}
	counts := [3]int{}
	for i := 0; i < 3000; i++ {
		counts[r.Weighted(1, 2, 7)]++
		if v := r.Range(3, 5); v < 3 || v > 5 {
			t.Fatalf("Range out of bounds: %d", v)
		}
	}
	if !(counts[0] < counts[1] && counts[1] < counts[2]) {
		t.Errorf("got %v, want increasing counts", counts)
	}
}
