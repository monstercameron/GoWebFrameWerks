//go:build js && wasm && !fwdev

package app

import "syscall/js"

// eventTrace is empty without -tags fwdev.
type eventTrace struct{}

func (*eventTrace) note(js.Value) {}

func (*eventTrace) span(string, float64) {}
