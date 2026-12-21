// Command gen writes the static page that tests/css-range/range.mjs loads in
// Chromium, Firefox and WebKit. The page's only CSS is what the framework's
// css package emits for the range pseudo-element helpers, so the browser test
// checks the framework output and not a hand-written copy of it.
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: gen <output.html>")
		os.Exit(2)
	}
	styled := css.Style(
		css.RawDecl("appearance", "none"),
		css.RawDecl("-webkit-appearance", "none"),
		css.Width(css.Px(300)),
		css.Height(css.Px(40)),
		css.RangeTrackWebKit(css.Height(css.Px(14)), css.Bg("rgb(250, 204, 21)")),
		css.RangeThumbWebKit(
			css.RawDecl("appearance", "none"), css.RawDecl("-webkit-appearance", "none"),
			css.Width(css.Px(31)), css.Height(css.Px(31)), css.Bg("rgb(220, 38, 38)"),
			css.RawDecl("border", "0"), css.RawDecl("border-radius", "0"),
		),
		css.RangeTrackGecko(css.Height(css.Px(14)), css.Bg("rgb(250, 204, 21)")),
		css.RangeProgressGecko(css.Height(css.Px(14)), css.Bg("rgb(22, 163, 74)")),
		css.RangeThumbGecko(
			css.Width(css.Px(31)), css.Height(css.Px(31)), css.Bg("rgb(220, 38, 38)"),
			css.RawDecl("border", "0"), css.RawDecl("border-radius", "0"),
		),
	)
	var b strings.Builder
	b.WriteString("<!doctype html><meta charset=\"utf-8\"><title>css range pseudo-elements</title><style>\n")
	b.WriteString("@layer fw-base, fw-base-state;\nbody{margin:0;background:#fff}\n")
	b.WriteString(".slot{position:absolute;left:20px;width:300px}\n")
	for _, e := range styled.StyleEntries() {
		fmt.Fprintf(&b, "@layer %s{%s}\n", e.Layer, e.CSS)
	}
	b.WriteString("</style>\n")
	// The control has no author rules, so a style found on the styled input
	// cannot come from the browser's own range appearance.
	fmt.Fprintf(&b, "<div class=\"slot\" style=\"top:40px\"><input id=\"styled\" class=\"%s\" type=\"range\" min=\"0\" max=\"100\" value=\"50\"></div>\n", styled.ClassName())
	b.WriteString("<div class=\"slot\" style=\"top:140px\"><input id=\"plain\" type=\"range\" min=\"0\" max=\"100\" value=\"50\" style=\"width:300px\"></div>\n")
	if err := os.WriteFile(os.Args[1], []byte(b.String()), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
