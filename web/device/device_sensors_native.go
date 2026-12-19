//go:build !js || !wasm

package device

import (
	"context"
	"runtime"
)

// Gamepads returns a snapshot of currently connected gamepads.
func Gamepads() []GamepadState {
	return nil
}

// Network returns a snapshot from the Network Information API (or the Mock in ctx).
func Network(ctx context.Context) (NetworkInfo, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return NetworkInfo{}, err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return NetworkInfo{}, ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.NetworkErr != nil {
		return NetworkInfo{}, m.NetworkErr
	}
	return m.Network, nil
}

// ScreenOrientation returns a snapshot from screen.orientation (or the Mock in ctx).
func ScreenOrientation(ctx context.Context) (ScreenOrientationInfo, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return ScreenOrientationInfo{}, err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ScreenOrientationInfo{}, ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.OrientationErr != nil {
		return ScreenOrientationInfo{}, m.OrientationErr
	}
	return m.Orientation, nil
}

// HardwareConcurrency returns the logical CPU count from the Mock in ctx,
// falling back to runtime.NumCPU() on native targets.
func HardwareConcurrency(ctx context.Context) int {
	if m, ok := mockFromContext(ctx); ok {
		m.mu.RLock()
		cores := m.Cores
		m.mu.RUnlock()
		if cores > 0 {
			return cores
		}
	}
	if n := runtime.NumCPU(); n > 0 {
		return n
	}
	return 1
}

// PreferredLanguages returns a copy of the preferred BCP-47 language tags from the Mock in ctx.
func PreferredLanguages(ctx context.Context) []string {
	m, ok := mockFromContext(ctx)
	if !ok {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.Languages) == 0 {
		return nil
	}
	out := make([]string, len(m.Languages))
	copy(out, m.Languages)
	return out
}

// Vibrate triggers device vibration (recorded on the Mock in ctx on native builds).
func Vibrate(ctx context.Context, patternMs ...int) bool {
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.VibrateSupported {
		return false
	}
	cp := make([]int, len(patternMs))
	for i, ms := range patternMs {
		if ms > 0 {
			cp[i] = ms
		}
	}
	m.Vibrations = append(m.Vibrations, cp)
	return true
}
