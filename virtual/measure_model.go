package virtual

import (
	"math"
	"slices"
)

// defaultGuess is the height assumed for a row when neither ItemHeightFn nor
// ItemHeight gives a usable one.
const defaultGuess = 40

// aimKind says where a ScrollController call is still heading.
type aimKind uint8

const (
	aimNone aimKind = iota
	aimRow
	aimEnd
)

// rowRun is a half-open run of drawn row indices.
type rowRun struct{ start, end int }

// rowSize is a height the browser reported for one row.
type rowSize struct {
	index  int
	height float64
}

// measureModel holds the geometry of a list with measured rows. It knows
// nothing about the DOM. Every method that changes the geometry also moves
// scroll so that the rows the reader sees stay where they are.
type measureModel[K comparable] struct {
	keys     []K
	heights  []float64
	offsets  []float64 // offsets[i] is the top of row i; the last entry is the total
	live     []bool    // drawn, and measured since it was drawn
	scroll   float64
	viewport float64
	overscan int
	window   rowRun
	kept     []int // drawn rows outside window, ascending
	synced   bool
	stick    bool // StickToEnd
	atEnd    bool
	aim      aimKind
	aimKey   K
}

func validHeight(px float64) bool {
	return px > 0 && !math.IsInf(px, 1)
}

// firstGuess returns the height to assume for row index.
func firstGuess(index int, fallback float64, fn func(int) float64) float64 {
	if fn != nil {
		if px := fn(index); validHeight(px) {
			return px
		}
	}
	if validHeight(fallback) {
		return fallback
	}
	return defaultGuess
}

func (m *measureModel[K]) total() float64 {
	if len(m.offsets) == 0 {
		return 0
	}
	return m.offsets[len(m.offsets)-1]
}

func (m *measureModel[K]) endScroll() float64 {
	return math.Max(0, m.total()-m.viewport)
}

func (m *measureModel[K]) rebuildOffsets(from int) {
	for i := from; i < len(m.heights); i++ {
		m.offsets[i+1] = m.offsets[i] + m.heights[i]
	}
}

// visible returns the rows that cross the viewport.
func (m *measureModel[K]) visible() rowRun {
	n := len(m.heights)
	r := ComputeVariableRange(m.scroll, m.viewport, m.offsets, 0)
	if r.End <= r.Start && r.Start < n {
		r.End = r.Start + 1 // the viewport height is not known yet
	}
	return rowRun{r.Start, r.End}
}

// anchor picks the row to hold in place: the first visible one that was
// already measured. A row drawn only now has never been painted, so it may
// move, while the measured rows next to it may not.
func (m *measureModel[K]) anchor() int {
	vis := m.visible()
	if vis.start >= vis.end {
		return -1
	}
	for i := vis.start; i < vis.end; i++ {
		if m.live[i] {
			return i
		}
	}
	return vis.start
}

// goal returns the scroll offset that StickToEnd or a ScrollController call
// asks for, which wins over holding the reader's place.
func (m *measureModel[K]) goal() (float64, bool) {
	if m.aim == aimRow {
		if i := slices.Index(m.keys, m.aimKey); i >= 0 {
			return m.offsets[i], true
		}
		m.aim = aimNone
	}
	if m.stick && m.total() <= m.viewport {
		m.atEnd = true
	}
	if m.aim == aimEnd || (m.stick && m.atEnd) {
		return m.endScroll(), true
	}
	return 0, false
}

// moveTo sets the scroll offset and reports whether it changed.
func (m *measureModel[K]) moveTo(px float64) bool {
	px = math.Max(0, px)
	moved := px != m.scroll
	m.scroll = px
	return moved
}

// resize applies measured heights and the viewport height. hold is false when
// the page already shows the rows at these heights, so nothing has to be held.
// It reports whether scroll moved.
func (m *measureModel[K]) resize(sizes []rowSize, viewport float64, hold bool) bool {
	a := m.anchor()
	var y float64
	if a >= 0 {
		y = m.offsets[a] - m.scroll
	}
	first := len(m.heights)
	for _, s := range sizes {
		m.live[s.index] = true
		if m.heights[s.index] != s.height {
			m.heights[s.index] = s.height
			first = min(first, s.index)
		}
	}
	m.rebuildOffsets(first)
	m.viewport = viewport
	if px, ok := m.goal(); ok {
		return m.moveTo(px)
	}
	if !hold || a < 0 {
		return false
	}
	return m.moveTo(m.offsets[a] - y)
}

// orderChange is the difference between the model's keys and a new order.
// Rows before prefix and the last suffix rows are the same in both.
type orderChange[K comparable] struct {
	keys           []K
	prefix, suffix int
	moved          map[K]int // new index of every key between prefix and suffix
	guesses        map[int]float64
}

func diffOrder[K comparable](old, keys []K, guess func(int) float64) orderChange[K] {
	c := orderChange[K]{keys: keys}
	short := min(len(old), len(keys))
	for c.prefix < short && old[c.prefix] == keys[c.prefix] {
		c.prefix++
	}
	for c.suffix < short-c.prefix && old[len(old)-1-c.suffix] == keys[len(keys)-1-c.suffix] {
		c.suffix++
	}
	end := len(keys) - c.suffix
	c.moved = make(map[K]int, end-c.prefix)
	for i := c.prefix; i < end; i++ {
		c.moved[keys[i]] = i
	}
	known := make(map[K]struct{}, len(old)-c.suffix-c.prefix)
	for _, k := range old[c.prefix : len(old)-c.suffix] {
		known[k] = struct{}{}
	}
	c.guesses = make(map[int]float64)
	for i := c.prefix; i < end; i++ {
		if _, ok := known[keys[i]]; !ok {
			c.guesses[i] = guess(i)
		}
	}
	return c
}

// reorder applies c and reports whether scroll moved. Rows keep their height by
// key, and only new rows get a guess: a guess that changed while its row was not
// drawn would move the text with nothing to correct it.
func (m *measureModel[K]) reorder(c orderChange[K]) bool {
	old := *m
	n, oldN := len(c.keys), len(old.keys)
	// newIndex returns the new position of old row i, or -1 when it is gone.
	newIndex := func(i int) int {
		if i < c.prefix {
			return i
		}
		if i >= oldN-c.suffix {
			return i + n - oldN
		}
		if j, ok := c.moved[old.keys[i]]; ok {
			return j
		}
		return -1
	}

	m.keys = c.keys
	m.heights = make([]float64, n)
	m.live = make([]bool, n)
	m.offsets = make([]float64, n+1)
	for i := range old.keys {
		if j := newIndex(i); j >= 0 {
			m.heights[j], m.live[j] = old.heights[i], old.live[i]
		}
	}
	for i, px := range c.guesses {
		m.heights[i] = px
	}
	m.rebuildOffsets(0)

	if !m.synced {
		m.synced = true
		m.atEnd = m.stick && n == 0
		return false
	}
	if px, ok := m.goal(); ok {
		return m.moveTo(px)
	}
	if oldN == 0 {
		return false
	}
	return m.moveTo(m.placeAfterReorder(&old, newIndex))
}

// placeAfterReorder returns the scroll offset that keeps the reader's place in
// a new order. Most visible rows decide: when a single row moves away, as in a
// list sorted by last activity, the reader stays with the others.
func (m *measureModel[K]) placeAfterReorder(old *measureModel[K], newIndex func(int) int) float64 {
	vis := old.visible()
	type shift struct {
		by   float64
		live bool
	}
	shifts := make([]shift, 0, vis.end-vis.start)
	for i := vis.start; i < vis.end; i++ {
		if j := newIndex(i); j >= 0 {
			shifts = append(shifts, shift{by: m.offsets[j] - old.offsets[i], live: old.live[i]})
		}
	}
	if len(shifts) == 0 {
		return m.placeAfterRemoval(old, vis, newIndex)
	}

	near := func(a, b shift) bool { return math.Abs(a.by-b.by) <= old.viewport }
	best, votes := shifts[0], 0
	for _, a := range shifts {
		count := 0
		for _, b := range shifts {
			if near(a, b) {
				count++
			}
		}
		if count > votes || (count == votes && math.Abs(a.by) < math.Abs(best.by)) {
			best, votes = a, count
		}
	}
	if votes*2 < len(shifts) {
		return old.scroll // The rows were shuffled, so there is no place to hold.
	}
	pick := best
	picked := false
	for _, a := range shifts {
		if near(a, best) && (!picked || (a.live && !pick.live)) {
			pick, picked = a, true
		}
	}
	return old.scroll + pick.by
}

// placeAfterRemoval handles the case that every visible row is gone: the reader
// goes to where they were, right after the nearest earlier row that is left.
func (m *measureModel[K]) placeAfterRemoval(old *measureModel[K], vis rowRun, newIndex func(int) int) float64 {
	for i := vis.start - 1; i >= 0; i-- {
		if j := newIndex(i); j >= 0 {
			return m.offsets[j+1]
		}
	}
	for i := vis.end; i < len(old.keys); i++ {
		if newIndex(i) >= 0 {
			return 0
		}
	}
	return old.scroll // Nothing is left of the old list.
}

// wanted returns the rows to draw at the current scroll offset.
func (m *measureModel[K]) wanted() rowRun {
	n := len(m.keys)
	if m.total() <= 0 {
		// Every row is empty. Keep some drawn, so that they can grow.
		return rowRun{0, min(n, 2*m.overscan+1)}
	}
	r := ComputeVariableRange(m.scroll, m.viewport, m.offsets, m.overscan)
	return rowRun{r.Start, r.End}
}

// redraw moves the window to the current scroll offset and keeps the rows in
// inUse that fall outside it. It reports whether the drawn rows changed.
func (m *measureModel[K]) redraw(inUse []int) bool {
	window := m.wanted()
	var kept []int
	for _, i := range inUse {
		if i >= 0 && i < len(m.keys) && (i < window.start || i >= window.end) {
			at, _ := slices.BinarySearch(kept, i)
			kept = slices.Insert(kept, at, i)
		}
	}
	if window == m.window && slices.Equal(kept, m.kept) {
		return false
	}
	m.window, m.kept = window, kept
	return true
}

// runs returns the drawn rows as ascending runs with gaps between them.
func (m *measureModel[K]) runs() []rowRun {
	out := make([]rowRun, 0, 1+len(m.kept))
	add := func(r rowRun) {
		if r.start >= r.end {
			return
		}
		if len(out) > 0 && out[len(out)-1].end == r.start {
			out[len(out)-1].end = r.end
			return
		}
		out = append(out, r)
	}
	windowAdded := false
	for _, i := range m.kept {
		if !windowAdded && i >= m.window.end {
			add(m.window)
			windowAdded = true
		}
		add(rowRun{i, i + 1})
	}
	if !windowAdded {
		add(m.window)
	}
	return out
}

// settleAim ends a ScrollController call once every row it brought into view is
// measured, since only then is its offset final.
func (m *measureModel[K]) settleAim() {
	if m.aim == aimNone || m.wanted() != m.window {
		return
	}
	vis := m.visible()
	for i := vis.start; i < vis.end; i++ {
		if !m.live[i] {
			return
		}
	}
	m.aim = aimNone
}
