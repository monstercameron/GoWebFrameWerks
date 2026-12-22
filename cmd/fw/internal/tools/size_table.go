package tools

import (
	"fmt"
	"strings"
)

// SizeTable formats the package breakdown of a size report as the text table
// that `fw size` prints. Every row is shown, and the last row is the total, so
// a reader can check that the rows add up.
func SizeTable(rep SizeReport) string {
	if len(rep.Packages) == 0 {
		return ""
	}
	var b strings.Builder
	width := len("PACKAGE")
	for _, p := range rep.Packages {
		if len(p.Package) > width {
			width = len(p.Package)
		}
	}
	fmt.Fprintf(&b, "%-*s  %12s  %7s\n", width, "PACKAGE", "BYTES", "SHARE")
	var sum int64
	for _, p := range rep.Packages {
		sum += p.Bytes
		fmt.Fprintf(&b, "%-*s  %12d  %6.2f%%\n", width, p.Package, p.Bytes, percentOf(p.Bytes, rep.RawBytes))
	}
	fmt.Fprintf(&b, "%-*s  %12d  %6.2f%%\n", width, "TOTAL", sum, percentOf(sum, rep.RawBytes))
	if sum != rep.RawBytes {
		fmt.Fprintf(&b, "warning: rows sum to %d but the module is %d bytes\n", sum, rep.RawBytes)
	}
	return b.String()
}

func percentOf(part, whole int64) float64 {
	if whole <= 0 {
		return 0
	}
	return float64(part) * 100 / float64(whole)
}
