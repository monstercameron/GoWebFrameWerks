package vitals

import (
	"context"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func almostEqual(a, b, eps float64) bool {
	return math.Abs(a-b) <= eps
}

func TestRateThresholds(t *testing.T) {
	cases := []struct {
		name  MetricName
		value float64
		want  Rating
	}{
		// LCP: <= 2500 / <= 4000
		{MetricLCP, 0, RatingGood},
		{MetricLCP, 2499.9, RatingGood},
		{MetricLCP, 2500, RatingGood},
		{MetricLCP, 2500.1, RatingNeedsImprovement},
		{MetricLCP, 4000, RatingNeedsImprovement},
		{MetricLCP, 4000.1, RatingPoor},

		// INP: <= 200 / <= 500
		{MetricINP, 0, RatingGood},
		{MetricINP, 200, RatingGood},
		{MetricINP, 200.01, RatingNeedsImprovement},
		{MetricINP, 500, RatingNeedsImprovement},
		{MetricINP, 500.01, RatingPoor},

		// CLS: <= 0.1 / <= 0.25
		{MetricCLS, 0, RatingGood},
		{MetricCLS, 0.1, RatingGood},
		{MetricCLS, 0.1001, RatingNeedsImprovement},
		{MetricCLS, 0.25, RatingNeedsImprovement},
		{MetricCLS, 0.2501, RatingPoor},

		// FCP: <= 1800 / <= 3000
		{MetricFCP, 0, RatingGood},
		{MetricFCP, 1800, RatingGood},
		{MetricFCP, 1800.1, RatingNeedsImprovement},
		{MetricFCP, 3000, RatingNeedsImprovement},
		{MetricFCP, 3000.1, RatingPoor},

		// TTFB: <= 800 / <= 1800
		{MetricTTFB, 0, RatingGood},
		{MetricTTFB, 800, RatingGood},
		{MetricTTFB, 800.1, RatingNeedsImprovement},
		{MetricTTFB, 1800, RatingNeedsImprovement},
		{MetricTTFB, 1800.1, RatingPoor},

		// Edge cases
		{MetricLCP, math.NaN(), RatingPoor},
		{MetricCLS, math.Inf(1), RatingPoor},
		{MetricName("UNKNOWN"), 10, RatingPoor},
	}

	for _, tc := range cases {
		got := Rate(tc.name, tc.value)
		if got != tc.want {
			t.Errorf("Rate(%q, %v) = %q, want %q", tc.name, tc.value, got, tc.want)
		}
	}
}

func TestCLSAccumulatorSessionWindows(t *testing.T) {
	t.Run("nil and zero value safety", func(t *testing.T) {
		var nilAcc *CLSAccumulator
		if nilAcc.Add(0.1, 100, false) {
			t.Fatal("nil accumulator Add returned true")
		}
		if nilAcc.Value() != 0 || nilAcc.Entries() != 0 || nilAcc.SessionValue() != 0 {
			t.Fatal("nil accumulator returned non-zero state")
		}
		nilAcc.Reset()

		var zeroAcc CLSAccumulator
		if !zeroAcc.Add(0.05, 100, false) {
			t.Fatal("expected zero-value accumulator to accept first shift")
		}
		if !almostEqual(zeroAcc.Value(), 0.05, 1e-9) || zeroAcc.Entries() != 1 {
			t.Fatalf("got value=%v entries=%d, want 0.05 / 1", zeroAcc.Value(), zeroAcc.Entries())
		}
	})

	t.Run("ignores hadRecentInput and invalid entries", func(t *testing.T) {
		acc := NewCLSAccumulator()
		if acc.Add(0.5, 100, true) {
			t.Fatal("shift with hadRecentInput=true must be ignored")
		}
		if acc.Add(math.NaN(), 100, false) {
			t.Fatal("NaN value must be ignored")
		}
		if acc.Add(-0.1, 100, false) {
			t.Fatal("negative value must be ignored")
		}
		if acc.Add(0.1, math.NaN(), false) {
			t.Fatal("NaN startTime must be ignored")
		}
		if acc.Value() != 0 || acc.Entries() != 0 {
			t.Fatalf("expected 0 CLS after ignored entries, got %v (%d)", acc.Value(), acc.Entries())
		}

		// Valid shift followed by a recent-input shift does not affect session or peak.
		if !acc.Add(0.08, 200, false) {
			t.Fatal("expected peak update")
		}
		if acc.Add(0.9, 300, true) {
			t.Fatal("recent-input shift must not update peak")
		}
		if !almostEqual(acc.Value(), 0.08, 1e-9) || acc.Entries() != 1 {
			t.Fatalf("got %v (%d), want 0.08 (1)", acc.Value(), acc.Entries())
		}
	})

	t.Run("1s gap splits session windows and keeps peak", func(t *testing.T) {
		acc := NewCLSAccumulator()
		// Session 1: t=100, t=900 (gap 800ms < 1000ms), t=1899 (gap 999ms < 1000ms) -> 0.12
		if !acc.Add(0.04, 100, false) {
			t.Fatal("expected update on 1st shift")
		}
		if !acc.Add(0.05, 900, false) {
			t.Fatal("expected update on 2nd shift")
		}
		if !acc.Add(0.03, 1899, false) {
			t.Fatal("expected update on 3rd shift")
		}
		if !almostEqual(acc.Value(), 0.12, 1e-9) || acc.Entries() != 3 {
			t.Fatalf("session 1: got value=%v entries=%d, want 0.12 / 3", acc.Value(), acc.Entries())
		}

		// Session 2: exact 1000ms gap (2899 - 1899 == 1000) starts a new session.
		if acc.Add(0.05, 2899, false) {
			t.Fatal("smaller new session must not increase peak")
		}
		if !almostEqual(acc.SessionValue(), 0.05, 1e-9) {
			t.Fatalf("session 2 value = %v, want 0.05", acc.SessionValue())
		}
		if !almostEqual(acc.Value(), 0.12, 1e-9) || acc.Entries() != 3 {
			t.Fatalf("peak changed unexpectedly: %v (%d)", acc.Value(), acc.Entries())
		}

		// Session 2 grows to 0.15 -> overtakes session 1 peak.
		if !acc.Add(0.10, 3400, false) {
			t.Fatal("larger session 2 must update peak")
		}
		if !almostEqual(acc.Value(), 0.15, 1e-9) || acc.Entries() != 2 {
			t.Fatalf("peak after session 2: got %v (%d), want 0.15 (2)", acc.Value(), acc.Entries())
		}
	})

	t.Run("5s max window duration splits continuous shifts", func(t *testing.T) {
		acc := NewCLSAccumulator()
		// Shifts every 800ms (all gaps < 1000ms):
		// t = 0, 800, 1600, 2400, 3200, 4000, 4800 -> all within 5000ms of t=0 (7 shifts * 0.02 = 0.14).
		for i := 0; i < 7; i++ {
			if !acc.Add(0.02, float64(i*800), false) {
				t.Fatalf("shift %d should increase peak", i)
			}
		}
		if !almostEqual(acc.Value(), 0.14, 1e-9) || acc.Entries() != 7 {
			t.Fatalf("before 5s cap: got %v (%d), want 0.14 (7)", acc.Value(), acc.Entries())
		}

		// Next shift at t=5000 (gap 200ms < 1000ms, but 5000 - 0 == 5000 >= 5000) -> starts new session!
		if acc.Add(0.02, 5000, false) {
			t.Fatal("shift at 5s boundary should start a fresh session, not add to previous peak")
		}
		if !almostEqual(acc.SessionValue(), 0.02, 1e-9) {
			t.Fatalf("new session value = %v, want 0.02", acc.SessionValue())
		}
		if !almostEqual(acc.Value(), 0.14, 1e-9) || acc.Entries() != 7 {
			t.Fatalf("peak should remain 0.14 (7), got %v (%d)", acc.Value(), acc.Entries())
		}

		acc.Reset()
		if acc.Value() != 0 || acc.Entries() != 0 || acc.SessionValue() != 0 {
			t.Fatal("Reset did not clear CLSAccumulator state")
		}
	})
}

func TestINPAccumulatorP98(t *testing.T) {
	t.Run("nil, zero-value, invalid entries, and per-interaction max", func(t *testing.T) {
		var nilAcc *INPAccumulator
		if nilAcc.Add(1, 100) || nilAcc.Value() != 0 || nilAcc.Count() != 0 {
			t.Fatal("nil INPAccumulator should be a safe no-op")
		}
		nilAcc.Reset()

		var acc INPAccumulator
		if acc.Add(0, 200) {
			t.Fatal("interactionID=0 must be ignored")
		}
		if acc.Add(1, -5) || acc.Add(1, math.NaN()) {
			t.Fatal("negative and NaN durations must be ignored")
		}
		if acc.Count() != 0 {
			t.Fatalf("Count = %d, want 0", acc.Count())
		}

		// Same interaction ID emits multiple events (pointerdown, pointerup, click);
		// max latency wins and unique interaction count stays 1.
		if !acc.Add(42, 80) {
			t.Fatal("first interaction should report update")
		}
		if acc.Add(42, 40) {
			t.Fatal("smaller duration for same interaction should not update")
		}
		if !acc.Add(42, 160) {
			t.Fatal("larger duration for same interaction should update")
		}
		if acc.Count() != 1 || acc.Entries() != 1 || acc.Value() != 160 {
			t.Fatalf("got count=%d value=%v, want 1 / 160", acc.Count(), acc.Value())
		}
	})

	t.Run("98th percentile across 49, 50, 100, and 150 interactions", func(t *testing.T) {
		acc := NewINPAccumulator()

		// Add 49 interactions with durations 10..490 ms (step 10).
		// With N=49, floor(49/50)=0 -> worst interaction (490ms).
		for i := 1; i <= 49; i++ {
			acc.Add(uint64(i), float64(i*10))
		}
		if acc.Count() != 49 {
			t.Fatalf("Count = %d, want 49", acc.Count())
		}
		if acc.Value() != 490 {
			t.Fatalf("N=49 INP = %v, want 490", acc.Value())
		}

		// 50th interaction with huge outlier 999ms:
		// N=50, floor(50/50)=1 -> 1 outlier ignored -> 2nd worst = 490ms!
		acc.Add(50, 999)
		if acc.Count() != 50 {
			t.Fatalf("Count = %d, want 50", acc.Count())
		}
		if acc.Value() != 490 {
			t.Fatalf("N=50 INP = %v, want 490 (1 outlier ignored)", acc.Value())
		}

		// Fill up to 100 interactions: add 51..98 at 5ms, plus 2 more slow ones (99: 800ms, 100: 700ms).
		// Top 3 are now: 999, 800, 700, then 490.
		// N=100, floor(100/50)=2 -> 2 outliers ignored (999, 800) -> 3rd worst = 700ms!
		for i := 51; i <= 98; i++ {
			acc.Add(uint64(i), 5)
		}
		acc.Add(99, 800)
		acc.Add(100, 700)
		if acc.Count() != 100 {
			t.Fatalf("Count = %d, want 100", acc.Count())
		}
		if acc.Value() != 700 {
			t.Fatalf("N=100 INP = %v, want 700 (2 outliers ignored)", acc.Value())
		}

		// Add 50 more fast interactions (101..150 at 5ms):
		// N=150, floor(150/50)=3 -> 3 outliers ignored (999, 800, 700) -> 4th worst = 490ms!
		for i := 101; i <= 150; i++ {
			acc.Add(uint64(i), 5)
		}
		if acc.Count() != 150 {
			t.Fatalf("Count = %d, want 150", acc.Count())
		}
		if acc.Value() != 490 {
			t.Fatalf("N=150 INP = %v, want 490 (3 outliers ignored)", acc.Value())
		}

		acc.Reset()
		if acc.Count() != 0 || acc.Value() != 0 {
			t.Fatal("Reset did not clear INPAccumulator state")
		}
	})
}

func TestMetricTrackerDeltaAndDedup(t *testing.T) {
	tr := newMetricTracker()

	// Unreported 0-entry metric with forceIfUnreported=false is skipped.
	if _, ok := tr.prepare(MetricCLS, 0, 0, "navigate", false); ok {
		t.Fatal("expected skip for unreported 0-entry metric without force")
	}

	// Force-flushing CLS=0 emits once with Delta=0 and RatingGood.
	m1, ok := tr.prepare(MetricCLS, 0, 0, "", true)
	if !ok {
		t.Fatal("expected forced CLS=0 emission")
	}
	if m1.Value != 0 || m1.Delta != 0 || m1.Rating != RatingGood || m1.ID == "" || m1.NavigationType != "navigate" {
		t.Fatalf("unexpected m1: %+v", m1)
	}

	// Duplicate unchanged value is suppressed even when forced.
	if _, ok := tr.prepare(MetricCLS, 0, 0, "navigate", true); ok {
		t.Fatal("expected duplicate CLS=0 to be suppressed")
	}

	// Subsequent increase tracks exact delta and keeps the same metric ID.
	m2, ok := tr.prepare(MetricCLS, 0.15, 2, "reload", false)
	if !ok {
		t.Fatal("expected CLS increase emission")
	}
	if m2.ID != m1.ID {
		t.Fatalf("metric ID changed: %q vs %q", m2.ID, m1.ID)
	}
	if !almostEqual(m2.Delta, 0.15, 1e-9) || m2.Rating != RatingNeedsImprovement || m2.NavigationType != "reload" {
		t.Fatalf("unexpected m2: %+v", m2)
	}

	m3, ok := tr.prepare(MetricCLS, 0.30, 3, "reload", false)
	if !ok {
		t.Fatal("expected second CLS increase emission")
	}
	if !almostEqual(m3.Delta, 0.15, 1e-9) || m3.Rating != RatingPoor {
		t.Fatalf("unexpected m3: %+v", m3)
	}
}

func TestObserveWithReporterDeltaAndCleanup(t *testing.T) {
	t.Run("reporter fills fields and tracks deltas", func(t *testing.T) {
		rep := NewReporter()
		ctx := WithReporter(context.Background(), rep)

		var got []Metric
		stop := Observe(ctx, func(m Metric) {
			got = append(got, m)
		})
		defer stop()

		rep.Emit(Metric{Name: MetricLCP, Value: 1200, Entries: 1})
		rep.Emit(Metric{Name: MetricLCP, Value: 2800, Entries: 2})
		rep.Emit(Metric{Name: MetricTTFB, Value: 450, Entries: 1, NavigationType: "reload"})

		if len(got) != 3 {
			t.Fatalf("received %d metrics, want 3", len(got))
		}

		if got[0].Name != MetricLCP || got[0].Delta != 1200 || got[0].Rating != RatingGood || got[0].ID == "" || got[0].Timestamp.IsZero() {
			t.Fatalf("unexpected first metric: %+v", got[0])
		}
		if got[1].Name != MetricLCP || got[1].Delta != 1600 || got[1].Rating != RatingNeedsImprovement || got[1].ID != got[0].ID {
			t.Fatalf("unexpected second metric: %+v", got[1])
		}
		if got[2].Name != MetricTTFB || got[2].Delta != 450 || got[2].Rating != RatingGood || got[2].NavigationType != "reload" || got[2].ID == got[0].ID {
			t.Fatalf("unexpected third metric: %+v", got[2])
		}

		// Calling stop prevents subsequent deliveries and is idempotent.
		stop()
		stop()
		rep.Emit(Metric{Name: MetricFCP, Value: 900})
		if len(got) != 3 {
			t.Fatalf("received metric after stop: %d", len(got))
		}
	})

	t.Run("context cancellation cleans up observer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			rep := NewReporter()
			ctx, cancel := context.WithCancel(WithReporter(context.Background(), rep))

			count := 0
			Observe(ctx, func(Metric) { count++ })

			rep.Emit(Metric{Name: MetricFCP, Value: 500})
			if count != 1 {
				t.Fatalf("count = %d, want 1", count)
			}

			cancel()
			// Wait briefly for context.AfterFunc callback to finish unregistering.
			deadline := time.Now().Add(time.Second)
			for time.Now().Before(deadline) {
				before := count
				rep.Emit(Metric{Name: MetricFCP, Value: 600})
				if count == before {
					break
				}
				time.Sleep(time.Millisecond)
			}

			before := count
			rep.Emit(Metric{Name: MetricFCP, Value: 700})
			if count != before {
				t.Fatal("observer still received metrics after context cancellation")
			}
		})
	})

	t.Run("rx.Owner disposal cleans up observer synchronously", func(t *testing.T) {
		rep := NewReporter()
		ctx, owner := rx.NewRootContext(WithReporter(context.Background(), rep))

		count := 0
		Observe(ctx, func(Metric) { count++ })

		rep.Emit(Metric{Name: MetricCLS, Value: 0.05})
		if count != 1 {
			t.Fatalf("count = %d, want 1", count)
		}

		owner.Dispose()
		rep.Emit(Metric{Name: MetricCLS, Value: 0.20})
		if count != 1 {
			t.Fatalf("observer still received metrics after owner.Dispose(): count=%d", count)
		}

		// Observing with an already-disposed owner is a no-op.
		stop := Observe(ctx, func(Metric) { count++ })
		rep.Emit(Metric{Name: MetricINP, Value: 150})
		stop()
		if count != 1 {
			t.Fatalf("Observe on disposed owner should not register: count=%d", count)
		}
	})

	t.Run("cancelled context, nil callback, and nil reporter are safe", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		stop := Observe(ctx, func(Metric) { t.Fatal("should not run") })
		stop()

		stop2 := Observe(context.Background(), nil)
		stop2()

		stop3 := Observe(nil, func(Metric) {})
		stop3()

		var nilRep *Reporter
		nilRep.Emit(Metric{Name: MetricLCP, Value: 100})
	})
}
