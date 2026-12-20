//go:build fwdev

package devhook

// Warn reports a development-only diagnostic. It goes to the hook registered
// with SetWarnHook, or to the built-in println sink when none is set.
func Warn(msg string) {
	mu.RLock()
	fn := warnHook
	mu.RUnlock()
	if fn != nil {
		fn(msg)
		return
	}
	println("fw: " + msg)
}

// SetWarnHook registers a listener for Warn messages; nil restores the println sink.
func SetWarnHook(fn func(string)) {
	mu.Lock()
	warnHook = fn
	mu.Unlock()
}
