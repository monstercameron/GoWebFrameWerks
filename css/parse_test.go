package css

import (
	"math"
	"testing"
)

func TestParseNonNegFloatASCII(t *testing.T) {
	valid := []struct {
		in   string
		want float64
	}{
		{"0", 0},
		{"640", 640},
		{"+768", 768},
		{"768.5", 768.5},
		{".5", 0.5},
		{"1024.", 1024},
		{"1e3", 1000},
		{"1.5E+2", 150},
		{"500e-1", 50},
		{"0e999", 0},
		{"1e-400", 0},
	}
	for _, tc := range valid {
		got, ok := parseNonNegFloatASCII(tc.in)
		if !ok || math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("parseNonNegFloatASCII(%q) = (%v, %v), want (%v, true)", tc.in, got, ok, tc.want)
		}
	}

	invalid := []string{
		"",
		"+",
		"-",
		"-10",
		".",
		"12px",
		"NaN",
		"Inf",
		"+Inf",
		"1e",
		"1e+",
		"1e400",
		"1.2.3",
		" 640",
	}
	for _, in := range invalid {
		if got, ok := parseNonNegFloatASCII(in); ok {
			t.Errorf("parseNonNegFloatASCII(%q) = (%v, true), want (_, false)", in, got)
		}
	}
}

func TestParseNonNegIntASCII(t *testing.T) {
	for _, tc := range []struct {
		in     string
		want   int
		wantOK bool
	}{
		{"0", 0, true},
		{"42", 42, true},
		{"", 0, false},
		{"-1", 0, false},
		{"12a", 0, false},
		{"999999999999999", 0, false},
	} {
		got, ok := parseNonNegIntASCII(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("parseNonNegIntASCII(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}
