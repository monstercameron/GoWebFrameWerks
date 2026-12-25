package css

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// knownProps lists the CSS properties css.Decls accepts, sorted bytewise for
// binary search. Custom properties ("--name") are checked separately.
// A static array of constants keeps the table out of init and lets the linker
// drop it from binaries that never call Decls.
var knownProps = [...]string{
	"-moz-osx-font-smoothing",
	"-webkit-appearance",
	"-webkit-backdrop-filter",
	"-webkit-background-clip",
	"-webkit-box-orient",
	"-webkit-font-smoothing",
	"-webkit-line-clamp",
	"-webkit-mask",
	"-webkit-mask-image",
	"-webkit-mask-position",
	"-webkit-mask-repeat",
	"-webkit-mask-size",
	"-webkit-overflow-scrolling",
	"-webkit-tap-highlight-color",
	"-webkit-text-fill-color",
	"-webkit-text-size-adjust",
	"-webkit-text-stroke",
	"-webkit-text-stroke-color",
	"-webkit-text-stroke-width",
	"-webkit-touch-callout",
	"-webkit-user-select",
	"accent-color",
	"align-content",
	"align-items",
	"align-self",
	"alignment-baseline",
	"all",
	"animation",
	"animation-composition",
	"animation-delay",
	"animation-direction",
	"animation-duration",
	"animation-fill-mode",
	"animation-iteration-count",
	"animation-name",
	"animation-play-state",
	"animation-range",
	"animation-range-end",
	"animation-range-start",
	"animation-timeline",
	"animation-timing-function",
	"appearance",
	"aspect-ratio",
	"backdrop-filter",
	"backface-visibility",
	"background",
	"background-attachment",
	"background-blend-mode",
	"background-clip",
	"background-color",
	"background-image",
	"background-origin",
	"background-position",
	"background-position-x",
	"background-position-y",
	"background-repeat",
	"background-size",
	"baseline-shift",
	"block-size",
	"border",
	"border-block",
	"border-block-color",
	"border-block-end",
	"border-block-end-color",
	"border-block-end-style",
	"border-block-end-width",
	"border-block-start",
	"border-block-start-color",
	"border-block-start-style",
	"border-block-start-width",
	"border-block-style",
	"border-block-width",
	"border-bottom",
	"border-bottom-color",
	"border-bottom-left-radius",
	"border-bottom-right-radius",
	"border-bottom-style",
	"border-bottom-width",
	"border-collapse",
	"border-color",
	"border-end-end-radius",
	"border-end-start-radius",
	"border-image",
	"border-image-outset",
	"border-image-repeat",
	"border-image-slice",
	"border-image-source",
	"border-image-width",
	"border-inline",
	"border-inline-color",
	"border-inline-end",
	"border-inline-end-color",
	"border-inline-end-style",
	"border-inline-end-width",
	"border-inline-start",
	"border-inline-start-color",
	"border-inline-start-style",
	"border-inline-start-width",
	"border-inline-style",
	"border-inline-width",
	"border-left",
	"border-left-color",
	"border-left-style",
	"border-left-width",
	"border-radius",
	"border-right",
	"border-right-color",
	"border-right-style",
	"border-right-width",
	"border-spacing",
	"border-start-end-radius",
	"border-start-start-radius",
	"border-style",
	"border-top",
	"border-top-color",
	"border-top-left-radius",
	"border-top-right-radius",
	"border-top-style",
	"border-top-width",
	"border-width",
	"bottom",
	"box-decoration-break",
	"box-shadow",
	"box-sizing",
	"break-after",
	"break-before",
	"break-inside",
	"caption-side",
	"caret-color",
	"clear",
	"clip",
	"clip-path",
	"clip-rule",
	"color",
	"color-interpolation",
	"color-scheme",
	"column-count",
	"column-fill",
	"column-gap",
	"column-rule",
	"column-rule-color",
	"column-rule-style",
	"column-rule-width",
	"column-span",
	"column-width",
	"columns",
	"contain",
	"contain-intrinsic-block-size",
	"contain-intrinsic-height",
	"contain-intrinsic-inline-size",
	"contain-intrinsic-size",
	"contain-intrinsic-width",
	"container",
	"container-name",
	"container-type",
	"content",
	"content-visibility",
	"counter-increment",
	"counter-reset",
	"counter-set",
	"cursor",
	"direction",
	"display",
	"dominant-baseline",
	"empty-cells",
	"field-sizing",
	"fill",
	"fill-opacity",
	"fill-rule",
	"filter",
	"flex",
	"flex-basis",
	"flex-direction",
	"flex-flow",
	"flex-grow",
	"flex-shrink",
	"flex-wrap",
	"float",
	"font",
	"font-family",
	"font-feature-settings",
	"font-kerning",
	"font-language-override",
	"font-optical-sizing",
	"font-size",
	"font-size-adjust",
	"font-stretch",
	"font-style",
	"font-synthesis",
	"font-variant",
	"font-variant-caps",
	"font-variant-east-asian",
	"font-variant-ligatures",
	"font-variant-numeric",
	"font-variant-position",
	"font-variation-settings",
	"font-weight",
	"forced-color-adjust",
	"gap",
	"grid",
	"grid-area",
	"grid-auto-columns",
	"grid-auto-flow",
	"grid-auto-rows",
	"grid-column",
	"grid-column-end",
	"grid-column-gap",
	"grid-column-start",
	"grid-gap",
	"grid-row",
	"grid-row-end",
	"grid-row-gap",
	"grid-row-start",
	"grid-template",
	"grid-template-areas",
	"grid-template-columns",
	"grid-template-rows",
	"hanging-punctuation",
	"height",
	"hyphenate-character",
	"hyphens",
	"image-orientation",
	"image-rendering",
	"inline-size",
	"inset",
	"inset-block",
	"inset-block-end",
	"inset-block-start",
	"inset-inline",
	"inset-inline-end",
	"inset-inline-start",
	"isolation",
	"justify-content",
	"justify-items",
	"justify-self",
	"left",
	"letter-spacing",
	"lighting-color",
	"line-break",
	"line-clamp",
	"line-height",
	"list-style",
	"list-style-image",
	"list-style-position",
	"list-style-type",
	"margin",
	"margin-block",
	"margin-block-end",
	"margin-block-start",
	"margin-bottom",
	"margin-inline",
	"margin-inline-end",
	"margin-inline-start",
	"margin-left",
	"margin-right",
	"margin-top",
	"marker",
	"marker-end",
	"marker-mid",
	"marker-start",
	"mask",
	"mask-clip",
	"mask-composite",
	"mask-image",
	"mask-mode",
	"mask-origin",
	"mask-position",
	"mask-repeat",
	"mask-size",
	"mask-type",
	"max-block-size",
	"max-height",
	"max-inline-size",
	"max-width",
	"min-block-size",
	"min-height",
	"min-inline-size",
	"min-width",
	"mix-blend-mode",
	"object-fit",
	"object-position",
	"offset",
	"offset-anchor",
	"offset-distance",
	"offset-path",
	"offset-position",
	"offset-rotate",
	"opacity",
	"order",
	"orphans",
	"outline",
	"outline-color",
	"outline-offset",
	"outline-style",
	"outline-width",
	"overflow",
	"overflow-anchor",
	"overflow-block",
	"overflow-clip-margin",
	"overflow-inline",
	"overflow-wrap",
	"overflow-x",
	"overflow-y",
	"overscroll-behavior",
	"overscroll-behavior-block",
	"overscroll-behavior-inline",
	"overscroll-behavior-x",
	"overscroll-behavior-y",
	"padding",
	"padding-block",
	"padding-block-end",
	"padding-block-start",
	"padding-bottom",
	"padding-inline",
	"padding-inline-end",
	"padding-inline-start",
	"padding-left",
	"padding-right",
	"padding-top",
	"page",
	"page-break-after",
	"page-break-before",
	"page-break-inside",
	"paint-order",
	"perspective",
	"perspective-origin",
	"place-content",
	"place-items",
	"place-self",
	"pointer-events",
	"position",
	"print-color-adjust",
	"quotes",
	"resize",
	"right",
	"rotate",
	"row-gap",
	"ruby-align",
	"ruby-position",
	"scale",
	"scroll-behavior",
	"scroll-margin",
	"scroll-margin-block",
	"scroll-margin-bottom",
	"scroll-margin-inline",
	"scroll-margin-left",
	"scroll-margin-right",
	"scroll-margin-top",
	"scroll-padding",
	"scroll-padding-block",
	"scroll-padding-bottom",
	"scroll-padding-inline",
	"scroll-padding-left",
	"scroll-padding-right",
	"scroll-padding-top",
	"scroll-snap-align",
	"scroll-snap-stop",
	"scroll-snap-type",
	"scroll-timeline",
	"scroll-timeline-axis",
	"scroll-timeline-name",
	"scrollbar-color",
	"scrollbar-gutter",
	"scrollbar-width",
	"shape-image-threshold",
	"shape-margin",
	"shape-outside",
	"shape-rendering",
	"stop-color",
	"stop-opacity",
	"stroke",
	"stroke-dasharray",
	"stroke-dashoffset",
	"stroke-linecap",
	"stroke-linejoin",
	"stroke-miterlimit",
	"stroke-opacity",
	"stroke-width",
	"tab-size",
	"table-layout",
	"text-align",
	"text-align-last",
	"text-anchor",
	"text-combine-upright",
	"text-decoration",
	"text-decoration-color",
	"text-decoration-line",
	"text-decoration-skip-ink",
	"text-decoration-style",
	"text-decoration-thickness",
	"text-emphasis",
	"text-emphasis-color",
	"text-emphasis-position",
	"text-emphasis-style",
	"text-indent",
	"text-justify",
	"text-orientation",
	"text-overflow",
	"text-rendering",
	"text-shadow",
	"text-size-adjust",
	"text-transform",
	"text-underline-offset",
	"text-underline-position",
	"text-wrap",
	"top",
	"touch-action",
	"transform",
	"transform-box",
	"transform-origin",
	"transform-style",
	"transition",
	"transition-behavior",
	"transition-delay",
	"transition-duration",
	"transition-property",
	"transition-timing-function",
	"translate",
	"unicode-bidi",
	"user-select",
	"vector-effect",
	"vertical-align",
	"view-timeline",
	"view-timeline-axis",
	"view-timeline-name",
	"view-transition-name",
	"visibility",
	"white-space",
	"widows",
	"width",
	"will-change",
	"word-break",
	"word-spacing",
	"word-wrap",
	"writing-mode",
	"z-index",
	"zoom",
}

// isKnownProp reports whether prop is in knownProps.
func isKnownProp(prop string) bool {
	lo, hi := 0, len(knownProps)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		switch {
		case knownProps[mid] < prop:
			lo = mid + 1
		case knownProps[mid] > prop:
			hi = mid
		default:
			return true
		}
	}
	return false
}

func badDecl(msg string) {
	panic(errcode.New(errcode.CSSBadDecl, msg, nil))
}

// Decls parses a CSS declaration list such as "display: grid; gap: var(--s3)"
// into one Rule, so a whole sheet reads like the CSS it produces:
//
//	css.Style(css.Decls("display: grid; gap: var(--s3)"), css.Hover(css.Decls("opacity: .8")))
//
// Every property must be a known CSS property or a custom property ("--x"),
// and every value passes the same injection checks as RawDecl, so ';' inside a
// value, braces, comments, "</style", url(), image-set() and expression() are
// rejected. Decls is meant for package-level sheets: any mistake (unknown
// property, missing ':' or value, unsafe value) panics with a FW-* code when
// the package initialises, never at render time. A trailing ';' and empty
// segments are allowed. Later declarations of one property win. Because it is
// built from checked parts, Decls is not an escape hatch and fw vet does not
// report it; use RawDecl only for a property outside the table.
func Decls(list string) Rule {
	return parseDecls(list, false)
}

// DeclsFallback parses a CSS declaration list like Decls, but preserves
// distinct repeated declarations of the same property within this call in
// source order so progressive-enhancement fallbacks (such as
// "min-height: 100vh; min-height: 100dvh") survive emission. Exact duplicate
// values collapse, and a later rule overriding the same property replaces the
// earlier declarations.
func DeclsFallback(list string) Rule {
	return parseDecls(list, true)
}

func parseDecls(list string, keepDuplicates bool) Rule {
	out := make([]declRule, 0, strings.Count(list, ";")+1)
	for len(list) > 0 {
		var item string
		if i := strings.IndexByte(list, ';'); i >= 0 {
			item, list = list[:i], list[i+1:]
		} else {
			item, list = list, ""
		}
		item = trimASCIIWS(item)
		if item == "" {
			continue
		}
		colon := strings.IndexByte(item, ':')
		if colon < 0 {
			badDecl("css.Decls declaration has no ':'")
		}
		prop, val := trimASCIIWS(item[:colon]), trimASCIIWS(item[colon+1:])
		switch {
		case strings.HasPrefix(prop, "--"):
			if ValidateVarName(prop) != nil {
				badDecl("css.Decls invalid custom property " + quoteForMsg(prop))
			}
		case !isKnownProp(prop):
			badDecl("css.Decls unknown property " + quoteForMsg(prop))
		}
		if val == "" {
			badDecl("css.Decls declaration has no value")
		}
		mustValidCSSValue(val)
		out = append(out, declRule{prop: prop, val: val})
	}
	if len(out) == 0 {
		badDecl("css.Decls got an empty declaration list")
	}
	return multiDeclRule{decls: out, keepDuplicates: keepDuplicates}
}

// quoteForMsg returns s shortened and stripped of control bytes so a hostile
// property name cannot flood or forge a panic message.
func quoteForMsg(s string) string {
	if len(s) > 40 {
		s = s[:40]
	}
	b := make([]byte, 0, len(s)+2)
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x20 && c < 0x7f && c != '"' {
			b = append(b, c)
		} else {
			b = append(b, '?')
		}
	}
	return string(append(b, '"'))
}
