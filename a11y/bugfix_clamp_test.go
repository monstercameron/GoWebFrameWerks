package a11y

import (
	"context"
	"math"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSliderClampNaNAndInf(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)

	tests := []struct {
		name string
		in   float64
		want float64
	}{
		{name: "NaN", in: math.NaN(), want: 10},
		{name: "NegInf", in: math.Inf(-1), want: 10},
		{name: "PosInf", in: math.Inf(1), want: 90},
		{name: "below min", in: -5, want: 10},
		{name: "above max", in: 200, want: 90},
		{name: "normal", in: 50, want: 50},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSlider(ctx, SliderOptions{Min: 10, Max: 90, Step: 1, Value: tc.in})
			got := s.ValueSignal().Peek()
			if math.IsNaN(got) || math.IsInf(got, 0) || got != tc.want {
				t.Errorf("NewSlider Value got %v, want %v", got, tc.want)
			}
			pct := s.Percent(rx.Untracked())
			if math.IsNaN(pct) || math.IsInf(pct, 0) || pct < 0 || pct > 100 {
				t.Errorf("Slider.Percent got %v, want finite value in [0, 100]", pct)
			}
		})
	}

	t.Run("SetValue NaN and Inf", func(t *testing.T) {
		s := NewSlider(ctx, SliderOptions{Min: 10, Max: 90, Step: 1, Value: 50})
		s.SetValue(math.NaN())
		if got := s.ValueSignal().Peek(); math.IsNaN(got) || got != 10 {
			t.Errorf("SetValue(NaN) got %v, want 10", got)
		}
		s.SetValue(math.Inf(1))
		if got := s.ValueSignal().Peek(); math.IsInf(got, 0) || got != 90 {
			t.Errorf("SetValue(+Inf) got %v, want 90", got)
		}
		s.SetValue(math.Inf(-1))
		if got := s.ValueSignal().Peek(); math.IsInf(got, 0) || got != 10 {
			t.Errorf("SetValue(-Inf) got %v, want 10", got)
		}
	})
}

func TestClampFloatNaNAndInf(t *testing.T) {
	tests := []struct {
		name   string
		v      float64
		lo, hi float64
		want   float64
	}{
		{name: "NaN", v: math.NaN(), lo: 0, hi: 100, want: 0},
		{name: "NegInf", v: math.Inf(-1), lo: 0, hi: 100, want: 0},
		{name: "PosInf", v: math.Inf(1), lo: 0, hi: 100, want: 100},
		{name: "NaN with non-zero lo", v: math.NaN(), lo: 10, hi: 90, want: 10},
		{name: "normal", v: 42, lo: 0, hi: 100, want: 42},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := clampFloat(tc.v, tc.lo, tc.hi)
			if math.IsNaN(got) || math.IsInf(got, 0) || got != tc.want {
				t.Errorf("clampFloat(%v, %v, %v) got %v, want %v", tc.v, tc.lo, tc.hi, got, tc.want)
			}
		})
	}

	t.Run("ProgressBar NaN value", func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		t.Cleanup(root.Dispose)
		pb := NewProgressBar(ctx, ProgressOptions{Min: 0, Max: 100, Value: math.NaN()})
		if pct := pb.Percent(rx.Untracked()); math.IsNaN(pct) || math.IsInf(pct, 0) || pct < 0 || pct > 100 {
			t.Errorf("ProgressBar.Percent got %v, want finite value in [0, 100]", pct)
		}
	})
}
