package tw

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func parseTransition(val string) (css.Rule, bool) {
	switch val {
	case "none":
		return css.Transition("none"), true
	case "all":
		return TransitionAll, true
	case "colors":
		return TransitionColors, true
	case "opacity":
		return css.Transition("opacity 150ms cubic-bezier(0.4,0,0.2,1)"), true
	case "shadow":
		return css.Transition("box-shadow 150ms cubic-bezier(0.4,0,0.2,1)"), true
	case "transform":
		return TransitionTransform, true
	default:
		return nil, false
	}
}

func parseDuration(val string) (css.Rule, bool) {
	ms, ok := parsePositiveInt(val)
	if !ok {
		return nil, false
	}
	return Duration(ms), true
}

func parseEase(val string) (css.Rule, bool) {
	switch val {
	case "linear":
		return css.RawDecl("transition-timing-function", "linear"), true
	case "in":
		return css.RawDecl("transition-timing-function", "cubic-bezier(0.4,0,1,1)"), true
	case "out":
		return css.RawDecl("transition-timing-function", "cubic-bezier(0,0,0.2,1)"), true
	case "in-out":
		return css.RawDecl("transition-timing-function", "cubic-bezier(0.4,0,0.2,1)"), true
	default:
		return nil, false
	}
}

func transformRule(decls ...css.Rule) css.Rule {
	all := make([]css.Rule, 0, len(decls)+1)
	all = append(all, decls...)
	all = append(all, css.RawDecl("transform", twTransformValue))
	return css.Style(all...)
}

func parseTranslate(val string, neg bool) (css.Rule, bool) {
	var prop, v string
	if strings.HasPrefix(val, "x-") {
		prop = "--tw-translate-x"
		v = val[2:]
	} else if strings.HasPrefix(val, "y-") {
		prop = "--tw-translate-y"
		v = val[2:]
	} else {
		return nil, false
	}
	if v == "auto" {
		return nil, false
	}
	l, ok := parseEdgeLength(v, neg)
	if !ok {
		return nil, false
	}
	return transformRule(css.RawDecl(prop, string(l))), true
}

func isNonNegDecimal(s string) bool {
	if s == "" || len(s) > 8 || s[0] == '.' || s[len(s)-1] == '.' {
		return false
	}
	seenDot := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			continue
		}
		if c == '.' && !seenDot {
			seenDot = true
			continue
		}
		return false
	}
	return true
}

func isZeroDecimal(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' && s[i] != '.' {
			return false
		}
	}
	return true
}

func parseRotate(val string, neg bool) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if neg {
			arb = negateArbitraryLength(arb)
		}
		return transformRule(css.RawDecl("--tw-rotate", arb)), true
	}
	if !isNonNegDecimal(val) {
		return nil, false
	}
	deg := val + "deg"
	if neg && !isZeroDecimal(val) {
		deg = "-" + deg
	}
	return transformRule(css.RawDecl("--tw-rotate", deg)), true
}

func parseScale(val string, neg bool) (css.Rule, bool) {
	axis := byte(0)
	v := val
	if strings.HasPrefix(val, "x-") {
		axis = 'x'
		v = val[2:]
	} else if strings.HasPrefix(val, "y-") {
		axis = 'y'
		v = val[2:]
	}
	var scaleStr string
	if arb, ok := parseArbitraryValue(v); ok {
		if neg {
			arb = negateArbitraryLength(arb)
		}
		scaleStr = arb
	} else {
		n, ok := parsePositiveInt(v)
		if !ok {
			return nil, false
		}
		f := float64(n) / 100.0
		if neg && n != 0 {
			f = -f
		}
		scaleStr = strconv.FormatFloat(f, 'f', -1, 64)
	}
	switch axis {
	case 'x':
		return transformRule(css.RawDecl("--tw-scale-x", scaleStr)), true
	case 'y':
		return transformRule(css.RawDecl("--tw-scale-y", scaleStr)), true
	default:
		return transformRule(
			css.RawDecl("--tw-scale-x", scaleStr),
			css.RawDecl("--tw-scale-y", scaleStr),
		), true
	}
}

func parseSkew(val string, neg bool) (css.Rule, bool) {
	var prop, v string
	if strings.HasPrefix(val, "x-") {
		prop = "--tw-skew-x"
		v = val[2:]
	} else if strings.HasPrefix(val, "y-") {
		prop = "--tw-skew-y"
		v = val[2:]
	} else {
		return nil, false
	}
	if arb, ok := parseArbitraryValue(v); ok {
		if neg {
			arb = negateArbitraryLength(arb)
		}
		return transformRule(css.RawDecl(prop, arb)), true
	}
	n, ok := parsePositiveInt(v)
	if !ok {
		return nil, false
	}
	deg := strconv.Itoa(n) + "deg"
	if neg && n != 0 {
		deg = "-" + deg
	}
	return transformRule(css.RawDecl(prop, deg)), true
}

func parseOrigin(val string) (css.Rule, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		return css.RawDecl("transform-origin", arb), true
	}
	switch val {
	case "center", "top", "right", "bottom", "left":
		return css.RawDecl("transform-origin", val), true
	case "top-right":
		return css.RawDecl("transform-origin", "top right"), true
	case "bottom-right":
		return css.RawDecl("transform-origin", "bottom right"), true
	case "bottom-left":
		return css.RawDecl("transform-origin", "bottom left"), true
	case "top-left":
		return css.RawDecl("transform-origin", "top left"), true
	default:
		return nil, false
	}
}

func parseGradientStop(val string, build func(string) css.Rule) (css.Rule, bool) {
	col, ok := parseGradientColor(val)
	if !ok {
		return nil, false
	}
	return build(col), true
}

func parseGradientColor(val string) (string, bool) {
	if len(val) > 4 && val[0] == '[' {
		if idx := strings.LastIndex(val, "]/"); idx > 1 {
			pct, okPct := parseOpacityPercent(val[idx+2:])
			arb, okArb := parseArbitraryColor(val[:idx+1])
			if okPct && okArb {
				return "color-mix(in srgb," + arb + " " + strconv.Itoa(pct) + "%,transparent)", true
			}
			return "", false
		}
	}
	if arb, ok := parseArbitraryColor(val); ok {
		return arb, true
	}
	return LookupColor(val)
}

func parseArbitraryColor(raw string) (string, bool) {
	arb, ok := parseArbitraryValue(raw)
	if !ok {
		return "", false
	}
	if strings.HasPrefix(arb, "color:") {
		v := strings.TrimSpace(arb[len("color:"):])
		if v == "" {
			return "", false
		}
		return v, true
	}
	return arb, true
}
