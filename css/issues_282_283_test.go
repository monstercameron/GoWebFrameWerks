package css_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func TestIssue282DeclsFallbackPreservesFallbackDeclarations(t *testing.T) {
	s := css.Style(css.DeclsFallback("min-height: 100vh; min-height: 100dvh"))
	got := s.StyleEntries()[0].CSS
	if !strings.Contains(got, "min-height:100vh;min-height:100dvh") {
		t.Fatalf("fallback pair dropped: %s", got)
	}

	// Exact duplicate values still collapse to one declaration.
	dup := css.Style(css.DeclsFallback("display: block; display: block"))
	if g := dup.StyleEntries()[0].CSS; strings.Count(g, "display:block") != 1 {
		t.Fatalf("exact duplicate not collapsed: %s", g)
	}

	// A later rule overriding the property replaces earlier fallbacks.
	ov := css.Style(css.DeclsFallback("min-height: 100vh; min-height: 100dvh"), css.Decls("min-height: 50vh"))
	if g := ov.StyleEntries()[0].CSS; !strings.Contains(g, "min-height:50vh") || strings.Contains(g, "100vh") || strings.Contains(g, "100dvh") {
		t.Fatalf("later override did not replace fallbacks: %s", g)
	}

	// Variant fallback pairs are preserved too.
	v := css.Style(css.Hover(css.DeclsFallback("min-height: 100vh; min-height: 100dvh")))
	if g := v.StyleEntries()[0].CSS; !strings.Contains(g, "min-height:100vh;min-height:100dvh") {
		t.Fatalf("variant fallback pair dropped: %s", g)
	}
}

func TestIssue283NewTypedPropHelpers(t *testing.T) {
	s := css.Style(
		css.InlineSize(css.Px(200)),
		css.BlockSize(css.Px(100)),
		css.MinInlineSize(css.Px(0)),
		css.MaxInlineSize(css.Px(400)),
		css.PaddingBlockStart(css.Px(4)),
		css.PaddingBlockEnd(css.Px(8)),
		css.PaddingInlineStart(css.Px(12)),
		css.PaddingInlineEnd(css.Px(16)),
		css.BorderBlockStart("1px solid red"),
		css.BorderBlockEnd("1px solid blue"),
		css.BorderInlineStart("1px solid green"),
		css.BorderInlineEnd("1px solid black"),
		css.BorderCollapse("collapse"),
		css.FontVariantNumeric("tabular-nums"),
		css.VerticalAlign("middle"),
		css.TextDecorationLine("underline"),
		css.TextDecorationColor("currentColor"),
		css.TextDecorationThickness(css.Px(2)),
		css.TextUnderlineOffset(css.Px(3)),
		css.Flex("none"),
		css.FlexShrink("0"),
		css.FlexWrapValue("nowrap"),
		css.AlignItems("baseline"),
		css.OverflowX("auto"),
		css.OverflowY("hidden"),
	)
	got := s.StyleEntries()[0].CSS
	for _, want := range []string{
		"inline-size:200px",
		"block-size:100px",
		"min-inline-size:0px",
		"max-inline-size:400px",
		"padding-block-start:4px",
		"padding-block-end:8px",
		"padding-inline-start:12px",
		"padding-inline-end:16px",
		"border-block-start:1px solid red",
		"border-block-end:1px solid blue",
		"border-inline-start:1px solid green",
		"border-inline-end:1px solid black",
		"border-collapse:collapse",
		"font-variant-numeric:tabular-nums",
		"vertical-align:middle",
		"text-decoration-line:underline",
		"text-decoration-color:currentColor",
		"text-decoration-thickness:2px",
		"text-underline-offset:3px",
		"flex:none",
		"flex-shrink:0",
		"flex-wrap:nowrap",
		"align-items:baseline",
		"overflow-x:auto",
		"overflow-y:hidden",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}
