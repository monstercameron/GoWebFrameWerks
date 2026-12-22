//go:build !fwdev

package rx_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestSignalConstructorsAllocateOnlyTheSignalWithoutFwdev pins the release cost
// of automatic naming at zero. The two allocations are the Signal and the
// equality closure of New, the same count the constructors had before names
// existed (measured on the parent commit); the naming call is compiled out.
// Why: a larger count would mean naming reached release builds.
func TestSignalConstructorsAllocateOnlyTheSignalWithoutFwdev(t *testing.T) {
	var sink *rx.Signal[int]
	if n := testing.AllocsPerRun(200, func() { sink = rx.New(1) }); n != 2 {
		t.Fatalf("rx.New allocations = %v, want 2", n)
	}
	eq := func(a, b int) bool { return a == b }
	if n := testing.AllocsPerRun(200, func() { sink = rx.NewEqual(1, eq) }); n != 1 {
		t.Fatalf("rx.NewEqual allocations = %v, want 1", n)
	}
	_ = sink
}
