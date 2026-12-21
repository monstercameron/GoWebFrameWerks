package rpc

import "testing"

// Source IDs are compared across tabs, each with its own process state, so they
// cannot come from a counter that every tab starts at the same value.
func TestCrossTabSourceIDIsNotACounter(t *testing.T) {
	a, b := nextCrossTabSourceID(), nextCrossTabSourceID()
	for _, id := range []string{a, b} {
		if id == "rpc-tab-1" || id == "rpc-tab-2" {
			t.Errorf("nextCrossTabSourceID: got %q, want a random ID", id)
		}
	}
	if a == b {
		t.Errorf("nextCrossTabSourceID: got %q twice, want distinct IDs", a)
	}
}
