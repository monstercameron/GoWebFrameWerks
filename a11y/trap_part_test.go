package a11y

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestNextTrapStop(t *testing.T) {
	cases := []struct {
		name          string
		counts        []int
		at            int
		forward, back int
	}{
		{"one part, at its edge", []int{3}, 0, 0, 0},
		{"one part, from outside", []int{3}, -1, 0, 0},
		{"three parts, from the first", []int{1, 1, 1}, 0, 1, 2},
		{"three parts, from the last", []int{1, 1, 1}, 2, 0, 1},
		{"three parts, from outside", []int{1, 1, 1}, -1, 0, 2},
		{"an empty part is passed over", []int{1, 0, 1}, 0, 2, 2},
		{"an empty first part, from outside", []int{0, 1, 1}, -1, 1, 2},
		{"only the current part has any", []int{0, 2, 0}, 1, 1, 1},
		{"nothing to focus", []int{0, 0}, 0, -1, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := nextTrapStop(tc.counts, tc.at, false); got != tc.forward {
				t.Errorf("forward got %d, want %d", got, tc.forward)
			}
			if got := nextTrapStop(tc.counts, tc.at, true); got != tc.back {
				t.Errorf("back got %d, want %d", got, tc.back)
			}
		})
	}
}

func TestTrapPartRegistration(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	s := getState(ctx)
	var own, also, toast h.ElRef
	changes := 0
	stop := s.watchTrapParts(func() { changes++ })

	child := owner.NewChild()
	TrapPart(rx.WithOwner(ctx, child), &toast)
	release := TrapPart(ctx, &own)
	got := s.partRefs([]*h.ElRef{&also})
	if len(got) != 3 || got[0] != &also || got[1] != &toast || got[2] != &own {
		t.Fatalf("parts got %v, want those of Also, then the registered ones in order", got)
	}
	release()
	release()
	if got := s.partRefs(nil); len(got) != 1 || got[0] != &toast {
		t.Fatalf("parts after release got %v, want the toast", got)
	}
	child.Dispose()
	if got := s.partRefs(nil); len(got) != 0 {
		t.Fatalf("parts after the owner went got %v, want none", got)
	}
	if changes != 4 {
		t.Errorf("open traps heard of %d changes, want 4", changes)
	}
	stop()
	TrapPart(ctx, &own)
	if changes != 4 {
		t.Error("a closed trap still hears of changes")
	}

	// Neither a missing element nor a context without a runtime may panic.
	TrapPart(ctx, nil)()
	TrapPart(context.Background(), &own)()
}
