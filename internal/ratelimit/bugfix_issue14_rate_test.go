package ratelimit

import (
	"math"
	"testing"
	"time"
)

// TestBugfixIssue14NonFiniteRateUsesDefault covers #14 item 9: a NaN or
// infinite RatePerSec must fall back to the default rate instead of denying
// every request for the key.
func TestBugfixIssue14NonFiniteRateUsesDefault(t *testing.T) {
	cases := []struct {
		name string
		rate float64
	}{
		{name: "NaN", rate: math.NaN()},
		{name: "positive infinity", rate: math.Inf(1)},
		{name: "negative infinity", rate: math.Inf(-1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := New(Config{RatePerSec: tc.rate, Burst: 1})
			start := time.Unix(1_000_000, 0)
			if ok, _ := l.AllowAt("k", start); !ok {
				t.Fatalf("first AllowAt got denied, want allowed")
			}
			// One second at the default rate refills at least one token.
			if ok, _ := l.AllowAt("k", start.Add(time.Second)); !ok {
				t.Fatalf("AllowAt after 1s got denied, want allowed at default rate %v", defaultRatePerSec)
			}
		})
	}
}
