//go:build !fwdev

// Package devhook provides zero-cost compile-time hooks for -tags fwdev
// (devtools, SignalRegistry hot-swap, and the reactive causal ring buffer).
// Outside -tags fwdev every function inlines to a no-op with 0 bytes overhead.
package devhook

const Enabled = false

// CausalEvent records one step in a reactive transaction chain (no-op when !fwdev).
type CausalEvent struct {
	Kind   string
	Target string
	Detail string
}

func RegisterSignal(key string, get func() any, set func(any) bool, typeTag string) {}
func UnregisterSignal(key string)                                                   {}
func SnapshotSignalsJSON() []byte                                                   { return nil }
func RestoreSignalsJSON(raw []byte) int                                             { return 0 }
func RecordCausal(ev CausalEvent)                                                   {}
func CausalSnapshot() []CausalEvent                                                 { return nil }
func ResetCausal()                                                                  {}

// EnterEventDispatch marks entry into a synchronous DOM event handler (no-op when !fwdev).
func EnterEventDispatch() {}

// LeaveEventDispatch marks exit from a synchronous DOM event handler (no-op when !fwdev).
func LeaveEventDispatch() {}

// InEventDispatch reports whether a synchronous DOM event handler is active (always false when !fwdev).
func InEventDispatch() bool { return false }

// AssertNotInEventDispatch panics in -tags fwdev if called inside a synchronous DOM event handler (no-op when !fwdev).
func AssertNotInEventDispatch(op string) {}
