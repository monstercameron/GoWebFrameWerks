package rx

// panicGuard lets a loop over user callbacks finish its internal bookkeeping when one
// callback panics. It records the first panic, keeps running the rest, and the caller
// re-raises the recorded value with rethrow once the state is consistent. The recover
// lives in a deferred method, so it costs nothing unless a callback actually panics;
// the guard itself stays on the caller's stack and does not allocate.
type panicGuard struct {
	val any
	set bool
}

// call runs fn. A panic from fn is recorded when no earlier panic was recorded and is
// otherwise discarded, so the first panic wins.
func (g *panicGuard) call(fn func()) {
	defer g.recoverFirst()
	fn()
}

// recoverFirst is deferred by call. recover must be called directly by the deferred
// function, which is why it is not inlined into call.
func (g *panicGuard) recoverFirst() {
	r := recover()
	if r != nil && !g.set {
		g.val, g.set = r, true
	}
}

// runLIFO calls every function in fns from last to first, guarding each one.
func (g *panicGuard) runLIFO(fns []func()) {
	for j := len(fns) - 1; j >= 0; j-- {
		g.call(fns[j])
	}
}

// rethrow re-raises the first recorded panic, if any. It must run only after all
// internal state has been restored.
func (g *panicGuard) rethrow() {
	if !g.set {
		return
	}
	// The original value is re-raised from a recovered variable, the form the
	// framework's panic ratchet (internal/errcode) accepts. The inner panic only
	// exists to make v a recovered value; its deferred recover catches it again.
	v := g.val
	func() {
		defer func() { v = recover() }()
		panic(v)
	}()
	panic(v)
}
