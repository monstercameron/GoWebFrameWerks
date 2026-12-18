package vitals_test

import (
	"context"
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/web/vitals"
)

func ExampleRate() {
	fmt.Println(vitals.Rate(vitals.MetricLCP, 1800))
	fmt.Println(vitals.Rate(vitals.MetricINP, 260))
	fmt.Println(vitals.Rate(vitals.MetricCLS, 0.30))
	// Output:
	// good
	// needs-improvement
	// poor
}

func ExampleCLSAccumulator() {
	acc := vitals.NewCLSAccumulator()

	// Session 1: two shifts within 1s -> 0.09 total.
	acc.Add(0.04, 100, false)
	acc.Add(0.05, 700, false)
	// Shifts caused by recent user input are excluded per W3C CLS spec.
	acc.Add(0.50, 900, true)
	// Session 2 (>= 1000ms gap): grows to 0.14 and becomes the new peak.
	acc.Add(0.06, 2000, false)
	acc.Add(0.08, 2500, false)

	fmt.Printf("cls=%.2f entries=%d rating=%s\n", acc.Value(), acc.Entries(), vitals.Rate(vitals.MetricCLS, acc.Value()))
	// Output:
	// cls=0.14 entries=2 rating=needs-improvement
}

func ExampleINPAccumulator() {
	acc := vitals.NewINPAccumulator()

	// Same interaction ID records its worst event duration (120ms > 40ms).
	acc.Add(1, 40)
	acc.Add(1, 120)

	// Fill up to 50 total interactions, including one 950ms outlier.
	// Per web-vitals P98 rules, 1 outlier is dropped per 50 interactions.
	for id := uint64(2); id <= 49; id++ {
		acc.Add(id, 60)
	}
	acc.Add(50, 950)

	fmt.Printf("count=%d inp=%.0fms rating=%s\n", acc.Count(), acc.Value(), vitals.Rate(vitals.MetricINP, acc.Value()))
	// Output:
	// count=50 inp=120ms rating=good
}

func ExampleObserve() {
	rep := vitals.NewReporter()
	ctx := vitals.WithReporter(context.Background(), rep)

	stop := vitals.Observe(ctx, func(m vitals.Metric) {
		fmt.Printf("%s value=%.0f delta=%.0f rating=%s\n", m.Name, m.Value, m.Delta, m.Rating)
	})
	defer stop()

	rep.Emit(vitals.Metric{Name: vitals.MetricLCP, Value: 1200, Entries: 1})
	rep.Emit(vitals.Metric{Name: vitals.MetricLCP, Value: 2800, Entries: 2})
	rep.Emit(vitals.Metric{Name: vitals.MetricTTFB, Value: 450, Entries: 1})
	// Output:
	// LCP value=1200 delta=1200 rating=good
	// LCP value=2800 delta=1600 rating=needs-improvement
	// TTFB value=450 delta=450 rating=good
}
