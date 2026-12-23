//go:build !js || !wasm

package testkit

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestDrawGate(t *testing.T) {
	t.Run("waits for another goroutine only", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var g drawGate
			g.flushChanged(true)
			start := time.Now()
			g.wait(time.Minute)
			if d := time.Since(start); d != 0 {
				t.Errorf("waited %v for a drawing of its own", d)
			}
			g.flushChanged(false)
			if got := g.foreignDrawings(); got != 0 {
				t.Errorf("foreign drawings got %d, want 0", got)
			}

			begun := make(chan struct{})
			go func() {
				g.flushChanged(true)
				close(begun)
				time.Sleep(time.Second)
				g.flushChanged(false)
			}()
			<-begun
			start = time.Now()
			g.wait(time.Minute)
			if d := time.Since(start); d != time.Second {
				t.Errorf("waited %v, want 1s", d)
			}
			if got := g.foreignDrawings(); got != 1 {
				t.Errorf("foreign drawings got %d, want 1", got)
			}
		})
	})
	t.Run("gives up once on a drawing that waits for the test", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var g drawGate
			begun, goOn := make(chan struct{}), make(chan struct{})
			go func() {
				g.flushChanged(true)
				close(begun)
				<-goOn
				g.flushChanged(false)
			}()
			<-begun
			start := time.Now()
			g.wait(2 * time.Second)
			g.wait(2 * time.Second)
			if d := time.Since(start); d != 2*time.Second {
				t.Errorf("two waits took %v, want 2s in all", d)
			}
			close(goOn)
		})
	})
}
