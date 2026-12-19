//go:build !js || !wasm

package intl

import "testing"

// TestFallbackMatchesBrowserNumbers checks the pure-Go formatter against text
// Chromium's Intl.NumberFormat produced for the same input. A server render
// formats with the fallback and the browser with Intl, so any difference is a
// hydration mismatch.
func TestFallbackMatchesBrowserNumbers(t *testing.T) {
	tests := []struct {
		name   string
		locale string
		v      float64
		opts   NumberOptions
		want   string
	}{
		{"percent max 1 trims zero", "en", 0.41, NumberOptions{Style: "percent", MaximumFractionDigits: 1}, "41%"},
		{"percent max 1 keeps digit", "en", 0.415, NumberOptions{Style: "percent", MaximumFractionDigits: 1}, "41.5%"},
		{"percent default", "en", 0.41, NumberOptions{Style: "percent"}, "41%"},
		{"percent default rounds", "en", 0.4167, NumberOptions{Style: "percent"}, "42%"},
		{"decimal default", "en", 12.5, NumberOptions{}, "12.5"},
		{"decimal default max 3", "en", 12.3456, NumberOptions{}, "12.346"},
		{"decimal min 2 pads", "en", 12, NumberOptions{MinimumFractionDigits: 2}, "12.00"},
		{"decimal max 2 trims", "en", 12.5, NumberOptions{MaximumFractionDigits: 2}, "12.5"},
		{"currency default two digits", "en", 12.5, NumberOptions{Style: "currency", Currency: "USD"}, "$12.50"},
		{"currency without minor unit", "en", 1500, NumberOptions{Style: "currency", Currency: "JPY"}, "¥1,500"},
		{"tie rounds away from zero", "en", 0.125, NumberOptions{MaximumFractionDigits: 2}, "0.13"},
		{"percent tie rounds up", "en", 0.125, NumberOptions{Style: "percent"}, "13%"},
		{"shortest decimal tie", "en", 1.005, NumberOptions{MaximumFractionDigits: 2}, "1.01"},
		{"carry into the integer", "en", 9.995, NumberOptions{MaximumFractionDigits: 2}, "10"},
		{"negative tie", "en", -0.125, NumberOptions{MaximumFractionDigits: 2}, "-0.13"},
		{"min 1 max 3 rounds", "en", 3.14159, NumberOptions{MinimumFractionDigits: 1, MaximumFractionDigits: 3}, "3.142"},
		{"min 1 max 3 keeps one", "en", 3.1, NumberOptions{MinimumFractionDigits: 1, MaximumFractionDigits: 3}, "3.1"},
		{"german separators", "de", 1234.5, NumberOptions{MaximumFractionDigits: 2}, "1.234,5"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatNumberFallback(tc.locale, tc.v, tc.opts); got != tc.want {
				t.Errorf("formatNumberFallback(%q, %v, %+v) = %q, want %q", tc.locale, tc.v, tc.opts, got, tc.want)
			}
		})
	}
}
