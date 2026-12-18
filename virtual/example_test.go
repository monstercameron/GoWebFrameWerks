package virtual_test

import (
	"fmt"

	"github.com/monstercameron/GoWebFrameWerks/virtual"
)

func ExampleComputeRange() {
	r := virtual.ComputeRange(
		400,  // scrollTop in px
		200,  // viewportHeight in px
		40,   // itemHeight in px
		1000, // totalCount
		2,    // overscan rows above & below
	)

	fmt.Printf("rows=[%d:%d) offsetTop=%.0f totalHeight=%.0f\n",
		r.Start, r.End, r.OffsetTop, r.TotalHeight)
	// Output:
	// rows=[8:17) offsetTop=320 totalHeight=40000
}
