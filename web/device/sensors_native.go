//go:build !js || !wasm

package device

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var (
	mockSensorMu          sync.RWMutex
	mockOrientation       OrientationReading
	mockMotion            MotionReading
	mockOrientationSigs   []*rx.Signal[OrientationReading]
	mockMotionSigs        []*rx.Signal[MotionReading]
	mockMotionPermState   = "granted"
	mockMotionPermErr     error
)

// SetMockOrientation updates the simulated orientation reading on native builds
// and broadcasts it to all active ObserveOrientation subscribers.
func SetMockOrientation(r OrientationReading) {
	mockSensorMu.Lock()
	mockOrientation = r
	sigs := make([]*rx.Signal[OrientationReading], len(mockOrientationSigs))
	copy(sigs, mockOrientationSigs)
	mockSensorMu.Unlock()

	for _, sig := range sigs {
		sig.Set(r)
	}
}

// SetMockMotion updates the simulated motion reading on native builds and
// broadcasts it to all active ObserveMotion subscribers.
func SetMockMotion(r MotionReading) {
	mockSensorMu.Lock()
	mockMotion = r
	sigs := make([]*rx.Signal[MotionReading], len(mockMotionSigs))
	copy(sigs, mockMotionSigs)
	mockSensorMu.Unlock()

	for _, sig := range sigs {
		sig.Set(r)
	}
}

// ObserveOrientation returns a reactive signal receiving simulated orientation
// readings from SetMockOrientation on native builds.
func ObserveOrientation(ctx context.Context) *rx.Signal[OrientationReading] {
	mockSensorMu.Lock()
	initial := mockOrientation
	sig := rx.New(initial)
	if scopeClosed(ctx) {
		mockSensorMu.Unlock()
		return sig
	}
	mockOrientationSigs = append(mockOrientationSigs, sig)
	mockSensorMu.Unlock()

	bindCleanup(ctx, func() {
		mockSensorMu.Lock()
		for i, s := range mockOrientationSigs {
			if s == sig {
				mockOrientationSigs = append(mockOrientationSigs[:i], mockOrientationSigs[i+1:]...)
				break
			}
		}
		mockSensorMu.Unlock()
	})
	return sig
}

// ObserveMotion returns a reactive signal receiving simulated motion readings
// from SetMockMotion on native builds.
func ObserveMotion(ctx context.Context) *rx.Signal[MotionReading] {
	mockSensorMu.Lock()
	initial := mockMotion
	sig := rx.New(initial)
	if scopeClosed(ctx) {
		mockSensorMu.Unlock()
		return sig
	}
	mockMotionSigs = append(mockMotionSigs, sig)
	mockSensorMu.Unlock()

	bindCleanup(ctx, func() {
		mockSensorMu.Lock()
		for i, s := range mockMotionSigs {
			if s == sig {
				mockMotionSigs = append(mockMotionSigs[:i], mockMotionSigs[i+1:]...)
				break
			}
		}
		mockSensorMu.Unlock()
	})
	return sig
}

// RequestMotionPermission returns the simulated motion permission state on
// native builds (defaulting to "granted", matching browsers without a gate).
func RequestMotionPermission(ctx context.Context) (string, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	mockSensorMu.RLock()
	state := mockMotionPermState
	err := mockMotionPermErr
	mockSensorMu.RUnlock()
	return state, err
}
