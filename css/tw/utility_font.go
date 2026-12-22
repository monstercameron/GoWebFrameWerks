package tw

import (
	"github.com/monstercameron/GoWebFrameWerks/css"
)

func parseFont(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if isNumericCSSValue(arb) {
			return css.RawDecl("font-weight", arb), true
		}
		return css.FontFamily(arb), true
	}
	switch val {
	case "thin":
		return css.RawDecl("font-weight", "100"), true
	case "extralight":
		return css.RawDecl("font-weight", "200"), true
	case "light":
		return css.RawDecl("font-weight", "300"), true
	case "normal":
		return FontNormal, true
	case "medium":
		return FontMedium, true
	case "semibold":
		return FontSemibold, true
	case "bold":
		return FontBold, true
	case "extrabold":
		return css.RawDecl("font-weight", "800"), true
	case "black":
		return css.RawDecl("font-weight", "900"), true
	case "sans":
		return FontSans, true
	case "serif":
		return css.RawDecl("font-family", "ui-serif,Georgia,Cambria,Times New Roman,Times,serif"), true
	case "mono":
		return FontMono, true
	default:
		return nil, false
	}
}

func parseLeading(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.LineHeight(arb), true
	}
	switch val {
	case "none":
		return LeadingNone, true
	case "tight":
		return LeadingTight, true
	case "snug":
		return css.LineHeight("1.375"), true
	case "normal":
		return LeadingNormal, true
	case "relaxed":
		return LeadingRelaxed, true
	case "loose":
		return css.LineHeight("2"), true
	}
	if n, ok := parsePositiveInt(val); ok && n >= 3 && n <= 12 {
		return css.LineHeight(string(Space(float64(n)))), true
	}
	return nil, false
}

func parseTracking(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.RawDecl("letter-spacing", arb), true
	}
	switch val {
	case "tighter":
		return css.RawDecl("letter-spacing", "-0.05em"), true
	case "tight":
		return TrackingTight, true
	case "normal":
		return TrackingNormal, true
	case "wide":
		return TrackingWide, true
	case "wider":
		return css.RawDecl("letter-spacing", "0.05em"), true
	case "widest":
		return css.RawDecl("letter-spacing", "0.1em"), true
	default:
		return nil, false
	}
}
