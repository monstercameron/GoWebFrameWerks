package tw

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func parseOpacity(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.RawDecl("opacity", arb), true
	}
	pct, ok := parseOpacityPercent(val)
	if !ok {
		return nil, false
	}
	return Opacity(pct), true
}

func parseZ(val string, neg bool) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if neg {
			return css.RawDecl("z-index", negateArbitraryLength(arb)), true
		}
		return css.RawDecl("z-index", arb), true
	}
	if !neg && val == "auto" {
		return css.RawDecl("z-index", "auto"), true
	}
	n, ok := parsePositiveInt(val)
	if !ok {
		return nil, false
	}
	if neg {
		n = -n
	}
	return Z(n), true
}

func parseGrid(val string) (css.Rule, bool) {
	if strings.HasPrefix(val, "cols-") {
		v := val[5:]
		if arb, ok := parseArbitraryValue(v); ok {
			return css.RawDecl("grid-template-columns", arb), true
		}
		if v == "none" {
			return css.RawDecl("grid-template-columns", "none"), true
		}
		n, ok := parsePositiveInt(v)
		if !ok || n < 1 || n > 12 {
			return nil, false
		}
		return GridCols(n), true
	}
	if strings.HasPrefix(val, "rows-") {
		v := val[5:]
		if arb, ok := parseArbitraryValue(v); ok {
			return css.RawDecl("grid-template-rows", arb), true
		}
		if v == "none" {
			return css.RawDecl("grid-template-rows", "none"), true
		}
		n, ok := parsePositiveInt(v)
		if !ok || n < 1 || n > 12 {
			return nil, false
		}
		return css.RawDecl("grid-template-rows", "repeat("+strconv.Itoa(n)+",minmax(0,1fr))"), true
	}
	return nil, false
}

func parseCol(val string) (css.Rule, bool) {
	if val == "auto" {
		return css.RawDecl("grid-column", "auto"), true
	}
	if !strings.HasPrefix(val, "span-") {
		return nil, false
	}
	v := val[5:]
	if v == "full" {
		return ColSpanFull, true
	}
	n, ok := parsePositiveInt(v)
	if !ok || n < 1 || n > 12 {
		return nil, false
	}
	return ColSpan(n), true
}

func parseInset(val string, neg bool) (css.Rule, bool) {
	if strings.HasPrefix(val, "x-") {
		l, ok := parseEdgeLength(val[2:], neg)
		if !ok {
			return nil, false
		}
		return css.Style(css.Left(l), css.Right(l)), true
	}
	if strings.HasPrefix(val, "y-") {
		l, ok := parseEdgeLength(val[2:], neg)
		if !ok {
			return nil, false
		}
		return css.Style(css.Top(l), css.Bottom(l)), true
	}
	if !neg && val == "0" {
		return Inset0, true
	}
	l, ok := parseEdgeLength(val, neg)
	if !ok {
		return nil, false
	}
	return css.RawDecl("inset", string(l)), true
}

func parsePositionEdge(prop, val string, neg bool) (css.Rule, bool) {
	l, ok := parseEdgeLength(val, neg)
	if !ok {
		return nil, false
	}
	return css.RawDecl(prop, string(l)), true
}

func parseEdgeLength(val string, neg bool) (css.Length, bool) {
	if !neg && val == "auto" {
		return css.Auto, true
	}
	if val == "full" {
		if neg {
			return css.Pct(-100), true
		}
		return css.Full, true
	}
	if frac, ok := parseFraction(val, neg); ok {
		return frac, true
	}
	return parseSpacingLength(val, neg)
}

func parseOverflow(val string) (css.Rule, bool) {
	switch val {
	case "auto":
		return OverflowAuto, true
	case "hidden":
		return OverflowHidden, true
	case "scroll":
		return OverflowScroll, true
	case "visible":
		return css.Overflow("visible"), true
	case "clip":
		return css.Overflow("clip"), true
	case "x-auto":
		return css.RawDecl("overflow-x", "auto"), true
	case "x-hidden":
		return css.RawDecl("overflow-x", "hidden"), true
	case "x-scroll":
		return css.RawDecl("overflow-x", "scroll"), true
	case "y-auto":
		return css.RawDecl("overflow-y", "auto"), true
	case "y-hidden":
		return css.RawDecl("overflow-y", "hidden"), true
	case "y-scroll":
		return css.RawDecl("overflow-y", "scroll"), true
	default:
		return nil, false
	}
}

func parseCursor(val string) (css.Rule, bool) {
	switch val {
	case "pointer":
		return CursorPointer, true
	case "not-allowed":
		return CursorNotAllowed, true
	case "auto", "default", "wait", "text", "move", "grab", "grabbing", "help", "crosshair":
		return css.RawDecl("cursor", val), true
	default:
		return nil, false
	}
}

func parseSelect(val string) (css.Rule, bool) {
	switch val {
	case "none":
		return SelectNone, true
	case "text", "all", "auto":
		return css.UserSelect(val), true
	default:
		return nil, false
	}
}

func parsePointerEvents(val string) (css.Rule, bool) {
	switch val {
	case "events-none":
		return PointerEventsNone, true
	case "events-auto":
		return css.PointerEvents("auto"), true
	default:
		return nil, false
	}
}

func parseWhiteSpace(val string) (css.Rule, bool) {
	switch val {
	case "normal", "nowrap", "pre", "pre-line", "pre-wrap", "break-spaces":
		return css.WhiteSpace(val), true
	default:
		return nil, false
	}
}

func parseBreak(val string) (css.Rule, bool) {
	switch val {
	case "normal":
		return css.Style(css.RawDecl("overflow-wrap", "normal"), css.RawDecl("word-break", "normal")), true
	case "words":
		return css.RawDecl("overflow-wrap", "break-word"), true
	case "all":
		return css.RawDecl("word-break", "break-all"), true
	default:
		return nil, false
	}
}

func parseList(val string) (css.Rule, bool) {
	switch val {
	case "none", "disc", "decimal":
		return css.ListStyle(val), true
	default:
		return nil, false
	}
}

func parseSelf(val string) (css.Rule, bool) {
	switch val {
	case "auto":
		return css.RawDecl("align-self", "auto"), true
	case "start":
		return css.RawDecl("align-self", "flex-start"), true
	case "center":
		return css.RawDecl("align-self", "center"), true
	case "end":
		return css.RawDecl("align-self", "flex-end"), true
	case "stretch":
		return css.RawDecl("align-self", "stretch"), true
	default:
		return nil, false
	}
}

func parseItems(val string) (css.Rule, bool) {
	switch val {
	case "start":
		return ItemsStart, true
	case "center":
		return ItemsCenter, true
	case "end":
		return ItemsEnd, true
	case "stretch":
		return ItemsStretch, true
	case "baseline":
		return css.RawDecl("align-items", "baseline"), true
	default:
		return nil, false
	}
}

func parseJustify(val string) (css.Rule, bool) {
	switch val {
	case "start":
		return JustifyStart, true
	case "center":
		return JustifyCenter, true
	case "end":
		return JustifyEnd, true
	case "between":
		return JustifyBetween, true
	case "around":
		return JustifyAround, true
	case "evenly":
		return JustifyEvenly, true
	default:
		return nil, false
	}
}

func parseFlex(val string) (css.Rule, bool) {
	switch val {
	case "row":
		return FlexRow, true
	case "row-reverse":
		return css.RawDecl("flex-direction", "row-reverse"), true
	case "col":
		return FlexCol, true
	case "col-reverse":
		return css.RawDecl("flex-direction", "column-reverse"), true
	case "wrap":
		return FlexWrap, true
	case "wrap-reverse":
		return css.RawDecl("flex-wrap", "wrap-reverse"), true
	case "nowrap":
		return css.RawDecl("flex-wrap", "nowrap"), true
	case "1":
		return Flex1, true
	case "auto":
		return css.RawDecl("flex", "1 1 auto"), true
	case "initial":
		return css.RawDecl("flex", "0 1 auto"), true
	case "none":
		return FlexNone, true
	default:
		return nil, false
	}
}

func parseOutline(val string) (css.Rule, bool) {
	switch val {
	case "none":
		return css.Style(css.Outline("2px solid transparent"), css.RawDecl("outline-offset", "2px")), true
	default:
		return nil, false
	}
}

func parseBox(val string) (css.Rule, bool) {
	switch val {
	case "border":
		return css.BoxSizing("border-box"), true
	case "content":
		return css.BoxSizing("content-box"), true
	default:
		return nil, false
	}
}

func parseOrder(val string, neg bool) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if neg {
			arb = negateArbitraryLength(arb)
		}
		return css.RawDecl("order", arb), true
	}
	if !neg {
		switch val {
		case "first":
			return css.RawDecl("order", "-9999"), true
		case "last":
			return css.RawDecl("order", "9999"), true
		case "none":
			return css.RawDecl("order", "0"), true
		}
	}
	n, ok := parsePositiveInt(val)
	if !ok || n < 1 {
		return nil, false
	}
	if neg {
		n = -n
	}
	return css.RawDecl("order", strconv.Itoa(n)), true
}
