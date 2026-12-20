//go:build js && wasm

package media

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

// WithProvider returns ctx unchanged on js/wasm where real browser Media APIs
// are used.
func WithProvider(ctx context.Context, _ Provider) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// SetProvider is a no-op on js/wasm where real browser Media APIs are used.
func SetProvider(_ Provider) (restore func()) {
	return func() {}
}

func defaultProvider() Provider {
	return nil
}

func resolveProvider(_ context.Context) Provider {
	return nil
}

type jsStreamHolder interface {
	jsValue() (js.Value, bool)
}

// JSStream returns the underlying browser js.Value MediaStream on js/wasm, or
// (nil, false) when unavailable.
func (s *MediaStream) JSStream() (any, bool) {
	b := s.getBackend()
	if b == nil {
		return nil, false
	}
	h, ok := b.(jsStreamHolder)
	if !ok {
		return nil, false
	}
	v, ok := h.jsValue()
	if !ok || v.IsUndefined() || v.IsNull() {
		return nil, false
	}
	return v, true
}

// --- UserMedia ---

func getUserMediaPlatform(ctx context.Context, constraints MediaConstraints) (StreamBackend, error) {
	nav, ok := getNavigatorJS()
	if !ok {
		return nil, ErrUnavailable
	}
	md, err := safeGetJS(nav, "mediaDevices")
	if err != nil {
		return nil, classifyMediaError(err)
	}
	if md.IsUndefined() || md.IsNull() || !hasJSFunction(md, "getUserMedia") {
		return nil, ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "media.UserMedia")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}

	jsConstraints, err := buildConstraintsJS(constraints)
	if err != nil {
		return nil, err
	}

	promise, err := safeCallJS(md, "getUserMedia", jsConstraints)
	if err != nil {
		return nil, err
	}

	val, err := awaitMediaPromise(ctx, promise, stopJSMediaStream)
	if err != nil {
		return nil, err
	}
	if val.IsUndefined() || val.IsNull() {
		return nil, ErrUnavailable
	}
	return &wasmStreamBackend{jsStream: val}, nil
}
