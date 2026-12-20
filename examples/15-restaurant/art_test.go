//go:build !js || !wasm

package restaurant

import (
	"math"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
)

func TestEveryDishAndCategoryHasArt(t *testing.T) {
	cat := menu.Default()
	for _, it := range cat.Items {
		if _, ok := dishMotifs[it.ID]; !ok {
			t.Errorf("dish %q has no drawing of its own", it.ID)
		}
	}
	for _, c := range menu.Categories {
		if categoryMotifs[c] == nil {
			t.Errorf("category %q has no drawing", c)
		}
	}
	for id := range dishMotifs {
		if _, ok := cat.Item(id); !ok {
			t.Errorf("drawing %q matches no dish", id)
		}
	}
}

func TestChairSpots(t *testing.T) {
	tests := []struct {
		name  string
		shape pos.Shape
		seats int
		want  int
	}{
		{"none", pos.Round, 0, 0},
		{"round two", pos.Round, 2, 2},
		{"square four", pos.Square, 4, 4},
		{"square merged eight", pos.Square, 8, 8},
		{"rect six", pos.Rect, 6, 6},
		{"rect eight", pos.Rect, 8, 8},
		{"stool is one mark", pos.Stool, 2, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := chairSpots(tc.shape, tc.seats)
			if len(got) != tc.want {
				t.Fatalf("got %d chairs, want %d", len(got), tc.want)
			}
			for _, c := range got {
				if c.X < 0 || c.Y < 0 || c.X+c.W > 64 || c.Y+c.H > 64 {
					t.Errorf("chair %+v leaves the 64 x 64 canvas", c)
				}
			}
		})
	}
}

func TestRoundChairsAreEvenlySpaced(t *testing.T) {
	got := chairSpots(pos.Round, 4)
	if got[0].X != got[2].X || got[1].Y != got[3].Y {
		t.Errorf("four round chairs should sit on the axes, got %+v", got)
	}
}

func TestRoundCount(t *testing.T) {
	tests := []struct {
		in   float64
		want int
	}{{-3, 0}, {math.NaN(), 0}, {0.4, 0}, {0.5, 1}, {12.6, 13}}
	for _, tc := range tests {
		if got := roundCount(tc.in); got != tc.want {
			t.Errorf("roundCount(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
