//go:build !js || !wasm

package device

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// RequestPointerLock requests pointer lock on the mounted element referenced by el.
func RequestPointerLock(_ *h.ElRef) error {
	return ErrUnavailable
}

// ExitPointerLock exits pointer lock on the document.
func ExitPointerLock() error {
	return ErrUnavailable
}

// PointerLocked returns a reactive rx.Getter[bool] reporting whether pointer lock
// is currently active, cleaning up listeners when ctx or its rx.Owner ends.
func PointerLocked(ctx context.Context) rx.Getter[bool] {
	m, ok := mockFromContext(ctx)
	if !ok {
		return rx.New(false).Get
	}
	m.mu.Lock()
	initial := m.PointerLock
	sig := rx.New(initial)
	if scopeClosed(ctx) {
		m.mu.Unlock()
		return sig.Get
	}
	m.pointerLockSigs = append(m.pointerLockSigs, sig)
	m.mu.Unlock()

	bindCleanup(ctx, func() {
		m.mu.Lock()
		for i, s := range m.pointerLockSigs {
			if s == sig {
				m.pointerLockSigs = append(m.pointerLockSigs[:i], m.pointerLockSigs[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
	})
	return sig.Get
}

// CanShare reports whether the browser supports sharing data via the Web Share API.
func CanShare(_ ShareData) bool {
	return false
}

// Share invokes the browser Web Share API (or records the share on the Mock in ctx).
func Share(ctx context.Context, data ShareData) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ShareErr != nil {
		return m.ShareErr
	}
	if !m.ShareSupported {
		return ErrUnsupportedShare
	}
	m.Shared = append(m.Shared, data)
	return nil
}

// IsFullscreen reports whether the document is currently in fullscreen mode.
func IsFullscreen() bool {
	return false
}

// RequestFullscreen requests fullscreen mode on the document element.
func RequestFullscreen(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FullscreenErr != nil {
		return m.FullscreenErr
	}
	m.Fullscreen = true
	return nil
}

// ExitFullscreen exits fullscreen mode if active.
func ExitFullscreen(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FullscreenErr != nil {
		return m.FullscreenErr
	}
	m.Fullscreen = false
	return nil
}

// WakeLockSentinel represents an active screen wake lock that can be released.
type WakeLockSentinel struct {
	mu       sync.Mutex
	released bool
	mock     *Mock
}

// Release releases the wake lock sentinel.
func (w *WakeLockSentinel) Release(ctx context.Context) error {
	if w == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	if w.released {
		w.mu.Unlock()
		return nil
	}
	w.released = true
	m := w.mock
	w.mu.Unlock()

	if m != nil {
		m.mu.Lock()
		m.WakeLockReleased = true
		err := m.WakeLockErr
		m.mu.Unlock()
		return err
	}
	return nil
}

// RequestWakeLock requests a screen wake lock sentinel.
func RequestWakeLock(ctx context.Context) (*WakeLockSentinel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return nil, ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.WakeLockErr != nil {
		return nil, m.WakeLockErr
	}
	m.WakeLockReleased = false
	return &WakeLockSentinel{mock: m}, nil
}

// QueryPermission queries the state of a named browser permission.
func QueryPermission(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if name == "" {
		return "", ErrEmptyPermission
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return "", ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.PermissionErr != nil {
		return "", m.PermissionErr
	}
	if state, exists := m.Permissions[name]; exists {
		return state, nil
	}
	return string(NotificationDefault), nil
}
