package tools

import (
	"fmt"
	"strings"
)

// SizeTable formats `fw size` as text: the Wasm package breakdown, then the CSS
// split by source. Each table ends in a TOTAL row, so a reader can check that
// its rows add up. A table with nothing measured says what to pass.
func SizeTable(rep SizeReport) string {
	var b strings.Builder
	if len(rep.Packages) > 0 {
		writePackageTable(&b, rep)
	}
	writeCSSTable(&b, rep.CSS)
	return b.String()
}

func writePackageTable(b *strings.Builder, rep SizeReport) {
	width := len("PACKAGE")
	for _, p := range rep.Packages {
		if len(p.Package) > width {
			width = len(p.Package)
		}
	}
	fmt.Fprintf(b, "%-*s  %12s  %7s\n", width, "PACKAGE", "BYTES", "SHARE")
	var sum int64
	for _, p := range rep.Packages {
		sum += p.Bytes
		fmt.Fprintf(b, "%-*s  %12d  %6.2f%%\n", width, p.Package, p.Bytes, percentOf(p.Bytes, rep.RawBytes))
	}
	fmt.Fprintf(b, "%-*s  %12d  %6.2f%%\n", width, "TOTAL", sum, percentOf(sum, rep.RawBytes))
	if sum != rep.RawBytes {
		fmt.Fprintf(b, "warning: rows sum to %d but the module is %d bytes\n", sum, rep.RawBytes)
	}
}

func writeCSSTable(b *strings.Builder, css *CSSSourceReport) {
	if css == nil {
		return
	}
	if len(css.Rows) == 0 {
		for _, n := range css.Notes {
			fmt.Fprintf(b, "%s\n", n)
		}
		return
	}
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	title := "CSS SOURCE"
	width := len(title)
	for _, r := range css.Rows {
		if len(r.Source) > width {
			width = len(r.Source)
		}
	}
	fmt.Fprintf(b, "%-*s  %12s  %12s  %7s\n", width, title, "RAW BYTES", "GZIP BYTES", "SHARE")
	var sum int64
	for _, r := range css.Rows {
		sum += r.RawBytes
		fmt.Fprintf(b, "%-*s  %12d  %12d  %6.2f%%\n", width, r.Source, r.RawBytes, r.GzipBytes, r.SharePct)
	}
	fmt.Fprintf(b, "%-*s  %12d  %12d  %6.2f%%\n", width, "TOTAL", sum, css.TotalGzipBytes, percentOf(sum, css.TotalRawBytes))
	for _, f := range css.Files {
		fmt.Fprintf(b, "  file %s (%s): %d raw, %d gzip\n", f.Name, f.Role, f.RawBytes, f.GzipBytes)
	}
	fmt.Fprintf(b, "  gzip per source is measured on that source alone, so it does not add to the TOTAL gzip exactly\n")
	for _, n := range css.Notes {
		fmt.Fprintf(b, "warning: %s\n", n)
	}
}

func percentOf(part, whole int64) float64 {
	if whole <= 0 {
		return 0
	}
	return float64(part) * 100 / float64(whole)
}
