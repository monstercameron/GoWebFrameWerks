//go:build !fwdev

// Package devtools provides zero-cost no-op stubs in default/production builds
// and structured reactive/error inspection hooks when built with -tags fwdev.
package devtools

import "context"

// SignalSnapshot describes a registered dev-keyed signal's current state.
type SignalSnapshot struct {
	Key     string
	TypeTag string
	Value   any
}

// CausalEvent records one step in a reactive transaction chain.
type CausalEvent struct {
	Kind   string
	Target string
	Detail string
}

// Install is a zero-cost no-op outside -tags fwdev builds.
func Install(_ context.Context) {}

// Signals returns nil outside -tags fwdev builds.
func Signals() []SignalSnapshot { return nil }

// CausalTrace returns nil outside -tags fwdev builds.
func CausalTrace() []CausalEvent { return nil }

// LastError returns nil outside -tags fwdev builds.
func LastError() []byte { return nil }

// RecordLastError is a no-op outside -tags fwdev builds.
func RecordLastError(_ []byte) {}

// SetSignal is a no-op outside -tags fwdev builds.
func SetSignal(_ string, _ any) bool { return false }
