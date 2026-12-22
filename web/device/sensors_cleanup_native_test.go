//go:build !js || !wasm

package device

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Cancelling the context must unsubscribe a sensor getter. The cleanup runs on
// its own goroutine, so the test waits for the registry to drop it before it
// publishes the next reading.
func TestCancelledSensorObserversStopReceivingReadings(t *testing.T) {
	sensorCounts := func() (int, int) {
		mockSensorMu.RLock()
		defer mockSensorMu.RUnlock()
		return len(mockMotionSigs), len(mockOrientationSigs)
	}
	motionBefore, orientationBefore := sensorCounts()
	t.Cleanup(func() {
		SetMockMotion(MotionReading{})
		SetMockOrientation(OrientationReading{})
	})

	SetMockMotion(MotionReading{})
	SetMockOrientation(OrientationReading{})
	ctx, cancel := context.WithCancel(context.Background())
	motion := ObserveMotion(ctx)
	orientation := ObserveOrientation(ctx)
	cancel()

	deadline := time.Now().Add(30 * time.Second)
	for {
		m, o := sensorCounts()
		if m == motionBefore && o == orientationBefore {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("observers still registered after cancel: motion %d, orientation %d", m-motionBefore, o-orientationBefore)
		}
		runtime.Gosched()
	}

	var nextMotion MotionReading
	nextMotion.AccelX = 5
	var nextOrientation OrientationReading
	nextOrientation.Alpha = 5
	SetMockMotion(nextMotion)
	SetMockOrientation(nextOrientation)
	if got := motion(rx.Untracked()); got != (MotionReading{}) {
		t.Errorf("cancelled motion getter received %+v", got)
	}
	if got := orientation(rx.Untracked()); got != (OrientationReading{}) {
		t.Errorf("cancelled orientation getter received %+v", got)
	}
}
