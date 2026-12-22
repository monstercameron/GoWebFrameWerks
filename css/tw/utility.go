package tw

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func parseUtility(u string) (css.Rule, bool) {
	if r, ok := lookupStaticUtility(u); ok {
		return r, true
	}

	// Negative utilities (margins, inset/positioning, z-index, transforms, order).
	if len(u) > 1 && u[0] == '-' {
		return parseNegativeUtility(u[1:])
	}

	dash := strings.IndexByte(u, '-')
	if dash <= 0 || dash == len(u)-1 {
		return nil, false
	}
	prefix := u[:dash]
	val := u[dash+1:]

	switch prefix {
	case "p":
		return parseSpacingRule(val, false, css.Padding)
	case "px":
		return parseSpacingRule(val, false, css.PaddingX)
	case "py":
		return parseSpacingRule(val, false, css.PaddingY)
	case "pt":
		return parseSpacingRule(val, false, css.PaddingTop)
	case "pr":
		return parseSpacingRule(val, false, css.PaddingRight)
	case "pb":
		return parseSpacingRule(val, false, css.PaddingBottom)
	case "pl":
		return parseSpacingRule(val, false, css.PaddingLeft)
	case "m":
		return parseSpacingRule(val, true, css.Margin)
	case "mx":
		return parseSpacingRule(val, true, css.MarginX)
	case "my":
		return parseSpacingRule(val, true, css.MarginY)
	case "mt":
		return parseSpacingRule(val, true, func(l css.Length) css.Rule { return css.RawDecl("margin-top", string(l)) })
	case "mr":
		return parseSpacingRule(val, true, func(l css.Length) css.Rule { return css.RawDecl("margin-right", string(l)) })
	case "mb":
		return parseSpacingRule(val, true, func(l css.Length) css.Rule { return css.RawDecl("margin-bottom", string(l)) })
	case "ml":
		return parseSpacingRule(val, true, func(l css.Length) css.Rule { return css.RawDecl("margin-left", string(l)) })
	case "gap":
		return parseGap(val)
	case "w":
		return parseWidth(val)
	case "h":
		return parseHeight(val)
	case "size":
		return parseSize(val)
	case "min":
		return parseMinSize(val)
	case "max":
		return parseMaxSize(val)
	case "bg":
		if arb, ok := parseArbitraryValue(val); ok {
			return css.Bg(arb), true
		}
		if col, ok := LookupColor(val); ok {
			return css.Bg(col), true
		}
		return nil, false
	case "from":
		return parseGradientStop(val, gradientFromRule)
	case "via":
		if val == "none" {
			return css.RawDecl("--tw-gradient-via-stops", "initial"), true
		}
		return parseGradientStop(val, gradientViaRule)
	case "to":
		return parseGradientStop(val, gradientToRule)
	case "text":
		return parseText(val)
	case "border":
		return parseBorder(val)
	case "rounded":
		return parseRounded(val)
	case "ring":
		return parseRing(val)
	case "shadow":
		return parseShadow(val)
	case "font":
		return parseFont(val)
	case "leading":
		return parseLeading(val)
	case "tracking":
		return parseTracking(val)
	case "opacity":
		return parseOpacity(val)
	case "z":
		return parseZ(val, false)
	case "grid":
		return parseGrid(val)
	case "col":
		return parseCol(val)
	case "inset":
		return parseInset(val, false)
	case "top":
		return parsePositionEdge("top", val, false)
	case "right":
		return parsePositionEdge("right", val, false)
	case "bottom":
		return parsePositionEdge("bottom", val, false)
	case "left":
		return parsePositionEdge("left", val, false)
	case "overflow":
		return parseOverflow(val)
	case "cursor":
		return parseCursor(val)
	case "select":
		return parseSelect(val)
	case "pointer":
		return parsePointerEvents(val)
	case "transition":
		return parseTransition(val)
	case "duration":
		return parseDuration(val)
	case "ease":
		return parseEase(val)
	case "whitespace":
		return parseWhiteSpace(val)
	case "break":
		return parseBreak(val)
	case "list":
		return parseList(val)
	case "self":
		return parseSelf(val)
	case "items":
		return parseItems(val)
	case "justify":
		return parseJustify(val)
	case "flex":
		return parseFlex(val)
	case "outline":
		return parseOutline(val)
	case "box":
		return parseBox(val)
	case "translate":
		return parseTranslate(val, false)
	case "rotate":
		return parseRotate(val, false)
	case "scale":
		return parseScale(val, false)
	case "skew":
		return parseSkew(val, false)
	case "origin":
		return parseOrigin(val)
	case "order":
		return parseOrder(val, false)
	default:
		return nil, false
	}
}

func parseNegativeUtility(u string) (css.Rule, bool) {
	dash := strings.IndexByte(u, '-')
	if dash <= 0 || dash == len(u)-1 {
		return nil, false
	}
	prefix := u[:dash]
	val := u[dash+1:]
	switch prefix {
	case "m":
		return parseNegSpacingRule(val, css.Margin)
	case "mx":
		return parseNegSpacingRule(val, css.MarginX)
	case "my":
		return parseNegSpacingRule(val, css.MarginY)
	case "mt":
		return parseNegSpacingRule(val, func(l css.Length) css.Rule { return css.RawDecl("margin-top", string(l)) })
	case "mr":
		return parseNegSpacingRule(val, func(l css.Length) css.Rule { return css.RawDecl("margin-right", string(l)) })
	case "mb":
		return parseNegSpacingRule(val, func(l css.Length) css.Rule { return css.RawDecl("margin-bottom", string(l)) })
	case "ml":
		return parseNegSpacingRule(val, func(l css.Length) css.Rule { return css.RawDecl("margin-left", string(l)) })
	case "z":
		return parseZ(val, true)
	case "inset":
		return parseInset(val, true)
	case "top":
		return parsePositionEdge("top", val, true)
	case "right":
		return parsePositionEdge("right", val, true)
	case "bottom":
		return parsePositionEdge("bottom", val, true)
	case "left":
		return parsePositionEdge("left", val, true)
	case "translate":
		return parseTranslate(val, true)
	case "rotate":
		return parseRotate(val, true)
	case "scale":
		return parseScale(val, true)
	case "skew":
		return parseSkew(val, true)
	case "order":
		return parseOrder(val, true)
	default:
		return nil, false
	}
}

// staticUtilities lists the utilities that need no parsing, in name order. A
// sorted slice avoids a map literal built at init; lookupStaticUtility binary-searches it.
var staticUtilities = [...]staticUtility{
	{"absolute", Absolute},
	{"antialiased", css.RawDecl("-webkit-font-smoothing", "antialiased")},
	{"bg-gradient-to-b", BgGradientToB},
	{"bg-gradient-to-bl", BgGradientToBL},
	{"bg-gradient-to-br", BgGradientToBR},
	{"bg-gradient-to-l", BgGradientToL},
	{"bg-gradient-to-r", BgGradientToR},
	{"bg-gradient-to-t", BgGradientToT},
	{"bg-gradient-to-tl", BgGradientToTL},
	{"bg-gradient-to-tr", BgGradientToTR},
	{"bg-none", BgNone},
	{"block", Block},
	{"border", Border},
	{"capitalize", Capitalize},
	{"container", Container},
	{"fixed", Fixed},
	{"flex", Flex},
	{"grid", Grid},
	{"grow", Grow},
	{"grow-0", css.RawDecl("flex-grow", "0")},
	{"hidden", Hidden},
	{"inline", Inline},
	{"inline-block", InlineBlock},
	{"inline-flex", InlineFlex},
	{"inline-grid", css.RawDecl("display", "inline-grid")},
	{"italic", css.RawDecl("font-style", "italic")},
	{"line-through", css.TextDecoration("line-through")},
	{"lowercase", Lowercase},
	{"no-underline", NoUnderline},
	{"normal-case", css.RawDecl("text-transform", "none")},
	{"not-italic", css.RawDecl("font-style", "normal")},
	{"not-sr-only", css.Style(
		css.Position("static"),
		css.Width(css.Auto),
		css.Height(css.Auto),
		css.Padding(css.Zero),
		css.Margin(css.Zero),
		css.Overflow("visible"),
		css.RawDecl("clip", "auto"),
		css.WhiteSpace("normal"),
	)},
	{"outline", css.RawDecl("outline-style", "solid")},
	{"overline", css.TextDecoration("overline")},
	{"relative", Relative},
	{"ring", ringRule(3)},
	{"rounded", Rounded},
	{"shadow", Shadow},
	{"shrink", css.RawDecl("flex-shrink", "1")},
	{"shrink-0", Shrink0},
	{"sr-only", SrOnly},
	{"static", css.Position("static")},
	{"sticky", Sticky},
	{"tabular-nums", css.RawDecl("font-variant-numeric", "tabular-nums")},
	{"transform", css.RawDecl("transform", twTransformValue)},
	{"transform-gpu", css.RawDecl("transform", twTransformGPUValue)},
	{"transform-none", css.RawDecl("transform", "none")},
	{"transition", TransitionColors},
	{"truncate", Truncate},
	{"underline", Underline},
	{"uppercase", Uppercase},
}

type staticUtility struct {
	name string
	rule css.Rule
}

// lookupStaticUtility returns the fixed rule for a utility name, if there is one.
func lookupStaticUtility(name string) (css.Rule, bool) {
	lo, hi := 0, len(staticUtilities)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		switch e := staticUtilities[mid].name; {
		case e < name:
			lo = mid + 1
		case e > name:
			hi = mid
		default:
			return staticUtilities[mid].rule, true
		}
	}
	return nil, false
}
