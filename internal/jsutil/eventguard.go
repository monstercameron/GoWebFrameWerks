package jsutil

import (
	"errors"
	"sync/atomic"
)

// ErrBlockingInEventHandler is returned when a Promise-backed or async browser
// API is awaited synchronously inside a DOM event handler in js/wasm, which
// would otherwise deadlock the single-threaded Go Wasm runtime.
var ErrBlockingInEventHandler = errors.New("gowebframewerks: cannot await a JS Promise synchronously inside a DOM event handler; wrap the async call in app.Go(ctx, func(ctx context.Context) { ... })")

var eventDispatchDepth atomic.Int32

// EnterEventDispatch increments the active synchronous DOM event-dispatch depth.
func EnterEventDispatch() {
	eventDispatchDepth.Add(1)
}

// ExitEventDispatch decrements the active synchronous DOM event-dispatch depth,
// clamping at 0 to protect against unbalanced exits.
func ExitEventDispatch() {
	for {
		cur := eventDispatchDepth.Load()
		if cur <= 0 {
			return
		}
		if eventDispatchDepth.CompareAndSwap(cur, cur-1) {
			return
		}
	}
}

// InEventDispatch reports whether code is currently executing synchronously
// inside a DOM event handler.
func InEventDispatch() bool {
	return eventDispatchDepth.Load() > 0
}
