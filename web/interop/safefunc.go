package interop

import (
	"context"
	"runtime"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// PanicError wraps a recovered panic value and captured stack trace from a
// panic-contained Go->JS callback registered via SafeFunc or ExposeFunc.
type PanicError struct {
	Value any
	Stack []byte
}

// Error returns the panic message prefixed with the ConcPanic code.
func (e *PanicError) Error() string {
	if e == nil {
		return ""
	}
	if err, ok := e.Value.(error); ok {
		return "[" + string(errcode.ConcPanic) + "] " + err.Error()
	}
	if s, ok := e.Value.(string); ok {
		return "[" + string(errcode.ConcPanic) + "] " + s
	}
	return "[" + string(errcode.ConcPanic) + "] panic recovered"
}

// Unwrap returns the panic value when it is an error.
func (e *PanicError) Unwrap() error {
	if e == nil {
		return nil
	}
	if err, ok := e.Value.(error); ok {
		return err
	}
	return nil
}

// captureStack captures the current goroutine stack using runtime.Stack
// directly (avoiding runtime/debug, which pulls fmt and reflect into Wasm).
func captureStack() []byte {
	buf := make([]byte, 4096)
	n := runtime.Stack(buf, false)
	return buf[:n]
}

func recoverToPanicError(r any) *PanicError {
	if r == nil {
		return nil
	}
	if pe, ok := r.(*PanicError); ok && pe != nil {
		return pe
	}
	return &PanicError{
		Value: r,
		Stack: captureStack(),
	}
}

func reportCallbackError(ctx context.Context, owner *rx.Owner, err error) {
	if err == nil {
		return
	}
	if owner == nil && ctx != nil {
		owner, _ = rx.OwnerFromContext(ctx)
	}
	if owner != nil && !owner.Disposed() {
		owner.ReportError(err)
	}
}

func bindSafeFuncCleanup(ctx context.Context, owner *rx.Owner, onRelease func()) func() {
	var (
		once     sync.Once
		mu       sync.Mutex
		stop     func() bool
		released bool
	)
	release := func() {
		once.Do(func() {
			mu.Lock()
			released = true
			s := stop
			stop = nil
			mu.Unlock()
			if s != nil {
				s()
			}
			if onRelease != nil {
				onRelease()
			}
		})
	}
	if owner != nil {
		owner.OnCleanup(release)
	}
	if ctx != nil && ctx.Done() != nil {
		s := context.AfterFunc(ctx, release)
		mu.Lock()
		if released {
			mu.Unlock()
			s()
		} else {
			stop = s
			mu.Unlock()
		}
	}
	return release
}
