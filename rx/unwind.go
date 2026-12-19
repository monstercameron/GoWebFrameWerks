package rx

// runLIFO calls fns from last to first. If one of them panics, the deferred call runs the
// remaining ones (fns[:j]) while the panic unwinds, so every function runs exactly once and
// the original panic value and stack propagate untouched. No recover is involved, and the
// defer is registered once per batch rather than once per callback.
func runLIFO(fns []func()) {
	j := len(fns)
	defer func() {
		if j > 0 {
			runLIFO(fns[:j])
		}
	}()
	for j > 0 {
		j--
		fns[j]()
	}
}
