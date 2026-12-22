package virtual

import (
	"math"
	"math/rand"
	"slices"
	"testing"
)

// fakePage lays rows out like a browser: drawn rows at their real height, the
// others as padding of the model's height.
type fakePage struct {
	m    measureModel[int]
	real map[int]float64
}

func newFakePage(keys []int, viewport, guess float64, real func(int) float64) *fakePage {
	p := &fakePage{real: make(map[int]float64)}
	p.m.viewport = viewport
	p.m.overscan = 3
	p.setKeys(keys, guess, real)
	return p
}

func (p *fakePage) setKeys(keys []int, guess float64, real func(int) float64) {
	for _, k := range keys {
		if _, ok := p.real[k]; !ok {
			p.real[k] = real(k)
		}
	}
	p.m.reorder(diffOrder(p.m.keys, keys, func(int) float64 { return guess }))
	p.m.redraw(nil)
}

// frame measures the drawn rows and draws missing ones until nothing changes,
// and returns where each visible row is after the first measurement, which is
// what the first frame paints.
func (p *fakePage) frame(t *testing.T) map[int]float64 {
	t.Helper()
	var painted map[int]float64
	for range 50 {
		var sizes []rowSize
		for i := p.m.window.start; i < p.m.window.end; i++ {
			sizes = append(sizes, rowSize{index: i, height: p.real[p.m.keys[i]]})
		}
		p.m.resize(sizes, p.m.viewport, true)
		if painted == nil {
			painted = p.positions()
		}
		if !p.redraw() {
			return painted
		}
	}
	t.Fatal("the window never settled")
	return nil
}

// redraw also forgets the rows that are no longer drawn, as their cleanup does.
func (p *fakePage) redraw() bool {
	changed := p.m.redraw(nil)
	for i := range p.m.live {
		if i < p.m.window.start || i >= p.m.window.end {
			p.m.live[i] = false
		}
	}
	return changed
}

func (p *fakePage) positions() map[int]float64 {
	out := make(map[int]float64)
	vis := p.m.visible()
	for i := vis.start; i < vis.end; i++ {
		out[p.m.keys[i]] = p.m.offsets[i] - p.m.scroll
	}
	return out
}

func ascending(from, to int) []int {
	out := make([]int, 0, to-from)
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}

func checkHeld(t *testing.T, what string, before, after map[int]float64, by float64) int {
	t.Helper()
	common := 0
	for k, y := range before {
		if got, ok := after[k]; ok {
			common++
			if math.Abs(got-(y-by)) > 1e-6 {
				t.Fatalf("%s: row %d got y %v, want %v", what, k, got, y-by)
			}
		}
	}
	return common
}

func TestMeasureModelHoldsVisibleRowsWhileScrolling(t *testing.T) {
	rng := rand.New(rand.NewSource(213))
	p := newFakePage(ascending(0, 1200), 600, 80, func(int) float64 {
		if rng.Intn(20) == 0 {
			return 900 + rng.Float64()*1500
		}
		return 20 + rng.Float64()*200
	})
	p.frame(t)
	compared := 0
	for i := range 2000 {
		before := p.positions()
		from := p.m.scroll
		p.m.scroll = min(max(0, from+rng.Float64()*900-400), p.m.endScroll())
		by := p.m.scroll - from
		p.redraw()
		if i%100 == 0 {
			p.m.viewport = 300 + rng.Float64()*600
		}
		if checkHeld(t, "scroll", before, p.frame(t), by) > 0 {
			compared++
		}
	}
	if compared < 1500 {
		t.Fatalf("got %d frames with a common row, want most of 2000", compared)
	}
}

func TestMeasureModelKeepsFirstGuessUntilMeasured(t *testing.T) {
	guess := 50.0
	fn := func(i int) float64 { return firstGuess(i, 0, func(int) float64 { return guess }) }
	var m measureModel[int]
	m.viewport, m.overscan = 100, 1
	m.reorder(diffOrder(m.keys, ascending(0, 10), fn))
	m.redraw(nil)
	m.resize([]rowSize{{index: 0, height: 70}}, 100, true)

	guess = 500
	m.reorder(diffOrder(m.keys, ascending(-1, 11), fn))
	want := []float64{500, 70, 50, 50, 50, 50, 50, 50, 50, 50, 50, 500}
	if !slices.Equal(m.heights, want) {
		t.Fatalf("heights: got %v, want %v", m.heights, want)
	}
}

func TestFirstGuessFallsBack(t *testing.T) {
	bad := func(int) float64 { return math.NaN() }
	for _, tc := range []struct {
		name     string
		fallback float64
		fn       func(int) float64
		want     float64
	}{
		{"function", 30, func(i int) float64 { return float64(i) }, 7},
		{"item height", 30, bad, 30},
		{"nothing usable", math.Inf(1), bad, defaultGuess},
		{"zero options", 0, nil, defaultGuess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstGuess(7, tc.fallback, tc.fn); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMeasureModelReorder(t *testing.T) {
	real := func(k int) float64 { return 30 + float64((k%7+7)%7)*20 }
	setup := func(t *testing.T, scroll float64) *fakePage {
		p := newFakePage(ascending(0, 100), 300, 50, real)
		p.frame(t)
		p.m.scroll = scroll
		p.redraw()
		p.frame(t)
		return p
	}
	without := func(from, to int) []int {
		return slices.DeleteFunc(ascending(0, 100), func(k int) bool { return k >= from && k < to })
	}

	t.Run("prepend at the top and further down", func(t *testing.T) {
		for _, scroll := range []float64{0, 2000} {
			p := setup(t, scroll)
			before := p.positions()
			p.setKeys(ascending(-30, 100), 50, real)
			if checkHeld(t, "prepend", before, p.frame(t), 0) != len(before) {
				t.Fatal("a visible row is gone")
			}
		}
	})
	t.Run("one visible row moves to the start", func(t *testing.T) {
		p := setup(t, 2000)
		before := p.positions()
		first := p.m.keys[p.m.visible().start]
		p.setKeys(append([]int{first}, without(first, first+1)...), 50, real)
		if got := checkHeld(t, "move", before, p.frame(t), 0); got != len(before)-1 {
			t.Fatalf("got %d rows still visible, want %d", got, len(before)-1)
		}
	})
	t.Run("the visible rows are removed", func(t *testing.T) {
		p := setup(t, 2000)
		vis := p.m.visible()
		p.setKeys(without(vis.start, vis.end+3), 50, real)
		p.frame(t)
		if got := p.m.keys[p.m.visible().start]; got != vis.end+3 {
			t.Fatalf("first visible row: got %d, want %d, the next one left", got, vis.end+3)
		}
	})
	t.Run("everything is replaced", func(t *testing.T) {
		p := setup(t, 2000)
		scroll := p.m.scroll
		p.setKeys(ascending(1000, 1100), 50, real)
		if p.m.scroll != scroll {
			t.Fatalf("scroll: got %v, want %v", p.m.scroll, scroll)
		}
	})
	t.Run("a shuffle does not carry the reader away", func(t *testing.T) {
		p := newFakePage(ascending(0, 1000), 600, 50, real)
		p.frame(t)
		p.m.scroll = 20000
		p.redraw()
		p.frame(t)
		scroll := p.m.scroll
		keys := ascending(0, 1000)
		rand.New(rand.NewSource(1)).Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
		p.setKeys(keys, 50, real)
		if p.m.scroll != scroll {
			t.Fatalf("scroll: got %v, want %v", p.m.scroll, scroll)
		}
	})
	t.Run("the list is emptied and filled", func(t *testing.T) {
		p := setup(t, 2000)
		p.setKeys(nil, 50, real)
		p.frame(t)
		p.setKeys(ascending(0, 100), 50, real)
		p.frame(t)
		if len(p.positions()) == 0 {
			t.Fatal("no rows are visible")
		}
	})
}

func TestMeasureModelRuns(t *testing.T) {
	var m measureModel[int]
	m.viewport, m.overscan = 100, 1
	m.reorder(diffOrder(nil, ascending(0, 100), func(int) float64 { return 50 }))
	m.scroll = 1000
	for _, tc := range []struct {
		name  string
		inUse []int
		want  []rowRun
	}{
		{"none", nil, []rowRun{{19, 23}}},
		{"inside", []int{20}, []rowRun{{19, 23}}},
		{"touching", []int{23, 18}, []rowRun{{18, 24}}},
		{"far on both sides", []int{90, 3, 4}, []rowRun{{3, 5}, {19, 23}, {90, 91}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.redraw(tc.inUse)
			if got := m.runs(); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMeasureModelEmptyRowsStayDrawn(t *testing.T) {
	p := newFakePage(ascending(0, 100), 300, 50, func(int) float64 { return 0 })
	p.frame(t)
	if p.m.window.end == 0 {
		t.Fatal("got no drawn rows, want some that can grow")
	}
}
