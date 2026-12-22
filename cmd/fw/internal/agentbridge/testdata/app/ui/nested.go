package ui

// picks counts the calls of pick, so each call does work the compiler keeps.
var picks []int

// pick panics when i is past the end of picks.
//
//go:noinline
func pick(i int) int {
	return picks[i]
}

// sumPicks calls pick on three lines. Only the middle call is out of range.
//
//go:noinline
func sumPicks(last int) int {
	picks = append(picks[:0], 1, 2, 3)
	total := pick(0)
	total += pick(last)
	total += pick(2)
	return total
}

//go:noinline
func outerPicks() int {
	return sumPicks(7) + 1
}

// pickNested is the click handler of the button.
func pickNested() {
	slowSink = uint32(outerPicks())
}
