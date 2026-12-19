//go:build fwdev && !production

package rx_test

// allocFwdevExtra is the allocs/op that -tags fwdev dev instrumentation (the
// devhook signal registry and trace spans) adds on top of the dev ceiling of
// each TestWave2AllocCeilings case, keyed by the case name as written in the
// table. Measured 2026-12-19 (go1.27.3 windows/arm64); unlisted cases add nothing.
func allocFwdevExtra(name string) float64 {
	switch name {
	case "Signal.Get tracked existing dep",
		"Signal.Set 1 subscriber",
		"Batch of 10 sets with 1 subscriber",
		"Batch of 100 sets with 1 subscriber",
		"Owner child create and dispose",
		"Owner root create and dispose",
		"KeyedList MoveKey with index watcher",
		"Selector switch 100 keys",
		"Store FieldSignal.Set",
		"Store FieldSignal.Update":
		return 1
	case "Signal.Set 100 subscribers", "Effect re-run":
		return 2
	}
	return 0
}
