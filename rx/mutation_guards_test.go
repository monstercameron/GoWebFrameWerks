package rx

import (
	"runtime"
	"testing"
	"time"
)

// TestMicrotaskAutoDelay pins the coalescing window: none on js/wasm, one
// millisecond on native hosts.
func TestMicrotaskAutoDelay(t *testing.T) {
	want := time.Millisecond
	if runtime.GOOS == "js" {
		want = 0
	}
	if got := microtaskAutoDelay(); got != want {
		t.Errorf("microtaskAutoDelay() = %v, want %v", got, want)
	}
}

// TestDerivedScratchTakeResets pins that take hands out the parked full order once
// and leaves the scratch without one.
func TestDerivedScratchTakeResets(t *testing.T) {
	var s derivedScratch[int, int]
	s.put(nil, 1, nil, nil, []int{3, 1, 2}, 7, true, false)
	_, _, _, _, order, ver, has := s.take()
	if !has || ver != 7 || len(order) != 3 {
		t.Fatalf("first take = (%v, %d, %v), want (3 entries, 7, true)", order, ver, has)
	}
	_, _, _, _, order, ver, has = s.take()
	if has || ver != 0 || order != nil {
		t.Errorf("second take = (%v, %d, %v), want (nil, 0, false)", order, ver, has)
	}
}
