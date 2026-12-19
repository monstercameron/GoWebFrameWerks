package virtual

import (
	"math"
	"testing"
)

func TestComputeTotalPagesOverflowSafe(t *testing.T) {
	tests := []struct {
		name  string
		total int
		size  int
		want  int
	}{
		{name: "zero total", total: 0, size: 10, want: 1},
		{name: "negative total", total: -5, size: 10, want: 1},
		{name: "zero size uses default", total: 21, size: 0, want: 3},
		{name: "negative size uses default", total: 21, size: -10, want: 3},
		{name: "exact multiple", total: 20, size: 10, want: 2},
		{name: "one over multiple", total: 21, size: 10, want: 3},
		{name: "MaxInt size 1", total: math.MaxInt, size: 1, want: math.MaxInt},
		{name: "MaxInt size 2", total: math.MaxInt, size: 2, want: (math.MaxInt-1)/2 + 1},
		{name: "MaxInt size MaxInt", total: math.MaxInt, size: math.MaxInt, want: 1},
		{name: "total 1 size MaxInt", total: 1, size: math.MaxInt, want: 1},
		{name: "MaxInt-5 size 10", total: math.MaxInt - 5, size: 10, want: (math.MaxInt-6)/10 + 1},
		{name: "half+10 equal", total: math.MaxInt/2 + 10, size: math.MaxInt/2 + 10, want: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := computeTotalPages(tc.total, tc.size); got != tc.want {
				t.Errorf("computeTotalPages(%d, %d) got %d, want %d", tc.total, tc.size, got, tc.want)
			}
		})
	}
}
