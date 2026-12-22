package tw

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func parseText(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if strings.HasPrefix(arb, "length:") {
			v := strings.TrimSpace(arb[len("length:"):])
			if v == "" {
				return nil, false
			}
			return css.RawDecl("font-size", v), true
		}
		if strings.HasPrefix(arb, "color:") {
			v := strings.TrimSpace(arb[len("color:"):])
			if v == "" {
				return nil, false
			}
			return css.Color(v), true
		}
		if looksLikeCSSLength(arb) {
			return css.RawDecl("font-size", arb), true
		}
		return css.Color(arb), true
	}
	switch val {
	case "xs":
		return TextXS, true
	case "sm":
		return TextSM, true
	case "base":
		return TextBase, true
	case "lg":
		return TextLG, true
	case "xl":
		return TextXL, true
	case "2xl":
		return Text2XL, true
	case "3xl":
		return Text3XL, true
	case "4xl":
		return Text4XL, true
	case "5xl":
		return Text5XL, true
	case "6xl":
		return css.FontSize(css.Rem(3.75)), true
	case "7xl":
		return css.FontSize(css.Rem(4.5)), true
	case "8xl":
		return css.FontSize(css.Rem(6)), true
	case "9xl":
		return css.FontSize(css.Rem(8)), true
	case "left":
		return TextLeft, true
	case "center":
		return TextCenter, true
	case "right":
		return TextRight, true
	case "justify":
		return css.TextAlign("justify"), true
	case "start":
		return css.TextAlign("start"), true
	case "end":
		return css.TextAlign("end"), true
	}
	if col, ok := LookupColor(val); ok {
		return css.Color(col), true
	}
	return nil, false
}

func parseBorder(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if strings.HasPrefix(arb, "length:") {
			v := strings.TrimSpace(arb[len("length:"):])
			if v == "" {
				return nil, false
			}
			return css.RawDecl("border-width", v), true
		}
		if strings.HasPrefix(arb, "color:") {
			v := strings.TrimSpace(arb[len("color:"):])
			if v == "" {
				return nil, false
			}
			return css.BorderColor(v), true
		}
		if looksLikeCSSLength(arb) {
			return css.RawDecl("border-width", arb), true
		}
		return css.BorderColor(arb), true
	}
	if len(val) > 2 && val[1] == '-' && val[2] == '[' {
		var side string
		switch val[0] {
		case 't':
			side = "top"
		case 'r':
			side = "right"
		case 'b':
			side = "bottom"
		case 'l':
			side = "left"
		}
		if side != "" {
			if arb, ok := parseArbitraryValue(val[2:]); ok {
				if looksLikeCSSLength(arb) {
					return css.RawDecl("border-"+side+"-width", arb), true
				}
				return css.RawDecl("border-"+side+"-color", arb), true
			}
		}
	}
	switch val {
	case "0":
		return Border0, true
	case "2":
		return Border2, true
	case "4":
		return css.Style(css.BorderWidth(css.Px(4)), css.RawDecl("border-style", "solid")), true
	case "8":
		return css.Style(css.BorderWidth(css.Px(8)), css.RawDecl("border-style", "solid")), true
	case "t":
		return css.Style(css.RawDecl("border-top-width", "1px"), css.RawDecl("border-top-style", "solid")), true
	case "r":
		return css.Style(css.RawDecl("border-right-width", "1px"), css.RawDecl("border-right-style", "solid")), true
	case "b":
		return css.Style(css.RawDecl("border-bottom-width", "1px"), css.RawDecl("border-bottom-style", "solid")), true
	case "l":
		return css.Style(css.RawDecl("border-left-width", "1px"), css.RawDecl("border-left-style", "solid")), true
	case "t-0":
		return css.RawDecl("border-top-width", "0px"), true
	case "r-0":
		return css.RawDecl("border-right-width", "0px"), true
	case "b-0":
		return css.RawDecl("border-bottom-width", "0px"), true
	case "l-0":
		return css.RawDecl("border-left-width", "0px"), true
	case "t-2":
		return css.Style(css.RawDecl("border-top-width", "2px"), css.RawDecl("border-top-style", "solid")), true
	case "r-2":
		return css.Style(css.RawDecl("border-right-width", "2px"), css.RawDecl("border-right-style", "solid")), true
	case "b-2":
		return css.Style(css.RawDecl("border-bottom-width", "2px"), css.RawDecl("border-bottom-style", "solid")), true
	case "l-2":
		return css.Style(css.RawDecl("border-left-width", "2px"), css.RawDecl("border-left-style", "solid")), true
	case "solid", "dashed", "dotted", "double", "none":
		return css.RawDecl("border-style", val), true
	}
	if col, ok := LookupColor(val); ok {
		return css.BorderColor(col), true
	}
	return parseSideBorder(val)
}

// parseSideBorder handles the per-side, axis and logical border utilities:
// border-{t,r,b,l,x,y,s,e} with an optional width of 0, 2, 4 or 8, and
// border-{side}-{color}. Widths map to the same 1px/2px/4px/8px steps as the
// base border utilities. Unknown sides, widths and empty suffixes are rejected.
func parseSideBorder(val string) (css.Rule, bool) {
	if len(val) == 0 {
		return nil, false
	}
	props := borderSideProps(val[0])
	if props == nil {
		return nil, false
	}
	switch {
	case len(val) == 1:
		return borderSideWidthRule(props, "1px"), true
	case val[1] != '-' || len(val) == 2:
		return nil, false
	}
	rest := val[2:]
	if width, ok := borderSideWidth(rest); ok {
		return borderSideWidthRule(props, width), true
	}
	col, ok := LookupColor(rest)
	if !ok {
		return nil, false
	}
	decls := make([]css.Rule, 0, len(props))
	for _, p := range props {
		decls = append(decls, css.RawDecl("border-"+p+"-color", col))
	}
	return css.Style(decls...), true
}

// borderSideProps returns the physical or logical edges a side letter covers,
// or nil for an unknown letter.
func borderSideProps(c byte) []string {
	switch c {
	case 't':
		return []string{"top"}
	case 'r':
		return []string{"right"}
	case 'b':
		return []string{"bottom"}
	case 'l':
		return []string{"left"}
	case 'x':
		return []string{"left", "right"}
	case 'y':
		return []string{"top", "bottom"}
	case 's':
		return []string{"inline-start"}
	case 'e':
		return []string{"inline-end"}
	}
	return nil
}

func borderSideWidth(s string) (string, bool) {
	switch s {
	case "0":
		return "0px", true
	case "2":
		return "2px", true
	case "4":
		return "4px", true
	case "8":
		return "8px", true
	}
	return "", false
}

func borderSideWidthRule(props []string, width string) css.Rule {
	decls := make([]css.Rule, 0, 2*len(props))
	for _, p := range props {
		decls = append(decls, css.RawDecl("border-"+p+"-width", width))
		if width != "0px" {
			decls = append(decls, css.RawDecl("border-"+p+"-style", "solid"))
		}
	}
	return css.Style(decls...)
}

func parseRounded(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.Radius(css.Length(arb)), true
	}
	switch val {
	case "none":
		return RoundedNone, true
	case "sm":
		return RoundedSM, true
	case "md":
		return RoundedMD, true
	case "lg":
		return RoundedLG, true
	case "xl":
		return RoundedXL, true
	case "2xl":
		return Rounded2XL, true
	case "3xl":
		return css.Radius(css.Rem(1.5)), true
	case "full":
		return RoundedFull, true
	default:
		return nil, false
	}
}

func ringRule(widthPx int) css.Rule {
	if widthPx == 0 {
		return css.Shadow("0 0 0 0px var(--tw-ring-color,transparent)")
	}
	return css.Shadow("0 0 0 " + strconv.Itoa(widthPx) + "px var(--tw-ring-color,rgb(59 130 246 / 50%))")
}

func parseRing(val string) (css.Rule, bool) {
	switch val {
	case "0":
		return ringRule(0), true
	case "1":
		return ringRule(1), true
	case "2":
		return ringRule(2), true
	case "4":
		return ringRule(4), true
	case "8":
		return ringRule(8), true
	case "inset":
		return css.Shadow("inset 0 0 0 3px var(--tw-ring-color,rgb(59 130 246 / 50%))"), true
	}
	if col, ok := LookupColor(val); ok {
		return css.RawDecl("--tw-ring-color", col), true
	}
	return nil, false
}

func parseShadow(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.Shadow(arb), true
	}
	switch val {
	case "none":
		return ShadowNone, true
	case "sm":
		return ShadowSM, true
	case "md":
		return ShadowMD, true
	case "lg":
		return ShadowLG, true
	case "xl":
		return ShadowXL, true
	case "2xl":
		return Shadow2XL, true
	case "inner":
		return css.Shadow("inset 0 2px 4px 0 rgb(0 0 0 / 5%)"), true
	default:
		return nil, false
	}
}
