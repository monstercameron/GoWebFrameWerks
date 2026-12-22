package ui

// stepSink keeps the compiler from dropping the calls of stepThree.
var stepSink []int

//go:noinline
func stepOne(n int) int {
	stepSink = append(stepSink[:0], n)
	return n + 1
}

//go:noinline
func stepTwo(n int) int {
	stepSink = append(stepSink, n)
	return n * 3
}

//go:noinline
func stepLast(n int) int {
	stepSink = append(stepSink, n)
	return n - 2
}

// stepThree calls three functions on three lines, which fw_wasm_debug steps
// over and into.
//
//go:noinline
func stepThree() int {
	first := stepOne(1)
	second := stepTwo(first)
	return stepLast(second)
}

// stepClick is the click handler of the button.
func stepClick() {
	slowSink = uint32(stepThree())
}
