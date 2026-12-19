package app

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
)

func TestHydrationFallbackObserverZeroAllocsWhenNil(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	restore := SetHydrationFallbackObserver(nil)
	defer restore()

	ev := HydrationFallbackEvent{
		Path:     "/products/42",
		NodePath: "0.2.1",
		Expected: "section",
		Actual:   "DIV",
		Reason:   "tag mismatch",
	}

	allocs := testing.AllocsPerRun(200, func() {
		ReportHydrationFallback(ev)
	})
	if allocs != 0 {
		t.Fatalf("ReportHydrationFallback allocs when nil = %v, want 0", allocs)
	}
}

func TestHydrationFallbackObserverDeliveryAndRestore(t *testing.T) {
	var events1 []HydrationFallbackEvent
	restore1 := SetHydrationFallbackObserver(func(ev HydrationFallbackEvent) {
		events1 = append(events1, ev)
	})
	defer restore1()

	before := time.Now()
	ReportHydrationFallback(HydrationFallbackEvent{
		Path:     "/checkout",
		NodePath: "0.1",
		Expected: "button",
		Actual:   "SPAN",
		Reason:   "tag mismatch at scope 0.1",
	})
	after := time.Now()

	if len(events1) != 1 {
		t.Fatalf("events1 len=%d, want 1", len(events1))
	}
	got := events1[0]
	if got.Path != "/checkout" || got.NodePath != "0.1" || got.Expected != "button" || got.Actual != "SPAN" {
		t.Fatalf("unexpected event fields: %+v", got)
	}
	if got.Timestamp.Before(before) || got.Timestamp.After(after) {
		t.Fatalf("auto Timestamp=%v outside [%v, %v]", got.Timestamp, before, after)
	}

	// Nested observer overrides and restores cleanly.
	explicitTS := time.Date(2026, 12, 18, 10, 30, 0, 0, time.UTC)
	var events2 []HydrationFallbackEvent
	restore2 := SetHydrationFallbackObserver(func(ev HydrationFallbackEvent) {
		events2 = append(events2, ev)
	})

	ReportHydrationFallback(HydrationFallbackEvent{
		Path:      "/orders",
		NodePath:  "1.0",
		Reason:    "missing element",
		Timestamp: explicitTS,
	})
	if len(events2) != 1 || !events2[0].Timestamp.Equal(explicitTS) {
		t.Fatalf("nested observer did not preserve explicit timestamp: %+v", events2)
	}
	if len(events1) != 1 {
		t.Fatalf("outer observer should not have fired while overridden")
	}

	// Restore inner -> outer becomes active again; calling restore2 twice is a no-op.
	restore2()
	restore2()

	ReportHydrationFallback(HydrationFallbackEvent{Path: "/after-restore"})
	if len(events1) != 2 || events1[1].Path != "/after-restore" {
		t.Fatalf("outer observer not restored: %+v", events1)
	}

	// Out-of-order restore does not clobber a newer observer.
	var newestFired atomic.Bool
	restoreNewest := SetHydrationFallbackObserver(func(HydrationFallbackEvent) {
		newestFired.Store(true)
	})
	defer restoreNewest()

	restore1() // stale restore must not overwrite newest
	ReportHydrationFallback(HydrationFallbackEvent{Path: "/newest"})
	if !newestFired.Load() {
		t.Fatal("stale restore clobbered newer observer")
	}
}

func TestHydrationFallbackObserverPanicSafetyAndConcurrency(t *testing.T) {
	restore := SetHydrationFallbackObserver(func(HydrationFallbackEvent) {
		panic("telemetry sink boom")
	})
	defer restore()

	// Must not panic caller.
	ReportHydrationFallback(HydrationFallbackEvent{Path: "/panic-test", Reason: "mismatch"})

	// Concurrent reporting and swapping must be race-free.
	var count atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if j%10 == 0 {
					r := SetHydrationFallbackObserver(func(HydrationFallbackEvent) {
						count.Add(1)
					})
					ReportHydrationFallback(HydrationFallbackEvent{Path: "/race"})
					r()
				} else {
					ReportHydrationFallback(HydrationFallbackEvent{Path: "/race"})
				}
			}
		}(i)
	}
	wg.Wait()
}
