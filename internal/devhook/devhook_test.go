//go:build !fwdev

package devhook

import "testing"

func TestNoOpStubs(t *testing.T) {
	if Enabled {
		t.Fatalf("Enabled = true under !fwdev build, want false")
	}

	called := false
	RegisterSignal("counter", func() any {
		called = true
		return 1
	}, func(any) bool {
		called = true
		return true
	}, "int")
	UnregisterSignal("counter")
	RecordCausal(CausalEvent{Kind: "set", Target: "counter", Detail: "1"})
	if snap := CausalSnapshot(); snap != nil {
		t.Fatalf("CausalSnapshot() = %v, want nil", snap)
	}
	ResetCausal()

	if called {
		t.Fatalf("callbacks were invoked under !fwdev build")
	}

	EnterEventDispatch()
	if InEventDispatch() {
		t.Fatalf("InEventDispatch() = true under !fwdev build, want false")
	}
	AssertNotInEventDispatch("blocking.op")
	LeaveEventDispatch()
	LeaveEventDispatch()
	if InEventDispatch() {
		t.Fatalf("InEventDispatch() = true after Leave under !fwdev build, want false")
	}
}
