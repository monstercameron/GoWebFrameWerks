package rx

// drain is the only panic boundary in rx. It calls step; if step panics, the deferred call
// calls step again while the panic unwinds, until a call returns normally. The original
// panic then continues to the caller with its value and stack untouched: nothing here
// recovers or re-panics.
//
// step must be resumable. It keeps its cursor in the caller's variables and advances the
// cursor BEFORE it invokes any user callback, so a call that is re-entered after a panic
// continues with the next unit of work instead of repeating the one that panicked.
//
// Every rx teardown path that must survive a panicking callback goes through this one
// function. A defer in each of those paths cost roughly 0.7 to 1 KB of Wasm apiece and
// slowed Owner.Dispose; one shared defer site does neither. step does not escape, so the
// closures callers pass stay on the stack.
func drain(step func()) {
	done := false
	defer func() {
		if !done {
			drain(step)
		}
	}()
	step()
	done = true
}

// popLIFO removes and returns the last function of *fs, or nil when it is empty. The slice
// shrinks before the caller invokes the function, which is what lets a re-entered step
// resume after a panic.
func popLIFO(fs *[]func()) func() {
	s := *fs
	n := len(s)
	if n == 0 {
		return nil
	}
	*fs = s[:n-1]
	return s[n-1]
}

// guardFlag runs publish and then clears *flag under mu, also when publish panics. It
// serves the publishing flags of TransitionController, OptimisticValue and
// SuspenseBoundary: a flag stuck on would stop them from ever publishing again.
func guardFlag(mu *mutex, flag *bool, publish func()) {
	published := false
	drain(func() {
		if !published {
			published = true
			publish()
		}
		mu.Lock()
		*flag = false
		mu.Unlock()
	})
}
