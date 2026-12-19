//go:build !js || !wasm

package device_test

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

func TestObserveOrientationAndCleanup(t *testing.T) {
	t.Cleanup(func() {
		device.SetMockOrientation(device.OrientationReading{})
	})

	ctx, owner := rx.NewRootContext(context.Background())

	initial := device.OrientationReading{Alpha: 10, Beta: 20, Gamma: 30, Absolute: true, Supported: true}
	device.SetMockOrientation(initial)

	sig := device.ObserveOrientation(ctx)
	if got := sig(rx.Untracked()); got != initial {
		t.Fatalf("initial orientation = %+v, want %+v", got, initial)
	}

	var observed []device.OrientationReading
	rx.Effect(ctx, func(_ context.Context, tr *rx.Track) {
		observed = append(observed, sig(tr))
	})

	next := device.OrientationReading{Alpha: 90, Beta: -15, Gamma: 45, Absolute: false, Supported: true}
	device.SetMockOrientation(next)

	if got := sig(rx.Untracked()); got != next {
		t.Fatalf("updated orientation = %+v, want %+v", got, next)
	}
	if len(observed) < 2 || observed[len(observed)-1] != next {
		t.Fatalf("observed orientation updates = %+v, want last %+v", observed, next)
	}

	// Dispose owner and verify further updates stop propagating to sig.
	owner.Dispose()
	afterDispose := device.OrientationReading{Alpha: 180, Beta: 0, Gamma: 0, Supported: true}
	device.SetMockOrientation(afterDispose)
	if got := sig(rx.Untracked()); got != next {
		t.Fatalf("orientation after owner.Dispose() = %+v, want unchanged %+v", got, next)
	}
}

func TestObserveMotionAndContextCancel(t *testing.T) {
	t.Cleanup(func() {
		device.SetMockMotion(device.MotionReading{})
	})

	ctx, cancel := context.WithCancel(context.Background())
	sig := device.ObserveMotion(ctx)

	update := device.MotionReading{
		AccelX:     1.5,
		AccelY:     -2.25,
		AccelZ:     0.5,
		GravityX:   0.0,
		GravityY:   9.81,
		GravityZ:   0.0,
		RotAlpha:   12.0,
		RotBeta:    -4.0,
		RotGamma:   1.25,
		IntervalMs: 16.0,
		Supported:  true,
	}
	device.SetMockMotion(update)

	if got := sig(rx.Untracked()); got != update {
		t.Fatalf("motion reading = %+v, want %+v", got, update)
	}

	cancel()
	// Wait briefly? context.AfterFunc runs asynchronously on cancel, so test
	// via rx.Owner for synchronous deterministic cleanup, and just verify
	// canceled ctx returns no further registration.
	canceledSig := device.ObserveMotion(ctx)
	device.SetMockMotion(device.MotionReading{AccelX: 99, Supported: true})
	if got := canceledSig(rx.Untracked()); got.AccelX == 99 {
		t.Fatalf("canceled ObserveMotion still subscribed: got %+v", got)
	}
}

func TestRequestMotionPermission(t *testing.T) {
	state, err := device.RequestMotionPermission(context.Background())
	if err != nil {
		t.Fatalf("RequestMotionPermission error = %v, want nil", err)
	}
	if state != "granted" {
		t.Fatalf("RequestMotionPermission state = %q, want %q", state, "granted")
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := device.RequestMotionPermission(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("RequestMotionPermission(canceled) error = %v, want context.Canceled", err)
	}
}
