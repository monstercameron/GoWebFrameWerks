package tw

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func parseSpacingRule(val string, allowAuto bool, build func(css.Length) css.Rule) (css.Rule, bool) {
	if allowAuto && val == "auto" {
		return build(css.Auto), true
	}
	l, ok := parseSpacingLength(val, false)
	if !ok {
		return nil, false
	}
	return build(l), true
}

func parseNegSpacingRule(val string, build func(css.Length) css.Rule) (css.Rule, bool) {
	l, ok := parseSpacingLength(val, true)
	if !ok {
		return nil, false
	}
	return build(l), true
}

func parseSpacingLength(val string, neg bool) (css.Length, bool) {
	if arb, ok := parseArbitraryValue(val); ok {
		if neg {
			return css.Length(negateArbitraryLength(arb)), true
		}
		return css.Length(arb), true
	}
	if val == "px" {
		if neg {
			return css.Px(-1), true
		}
		return css.Px(1), true
	}
	if val == "0" {
		return css.Zero, true
	}
	n, ok := parseSpacingNumber(val)
	if !ok {
		return "", false
	}
	if neg {
		n = -n
	}
	return Space(n), true
}

// parseSpacingNumber parses non-negative integers or ".5" half-step Tailwind
// spacing units (e.g. "0.5", "1", "2.5", "4", "12", "96") without regexp.
func parseSpacingNumber(s string) (float64, bool) {
	if s == "" || len(s) > 6 {
		return 0, false
	}
	dot := strings.IndexByte(s, '.')
	intPart := s
	half := false
	if dot >= 0 {
		intPart = s[:dot]
		fracPart := s[dot+1:]
		if fracPart != "5" || intPart == "" {
			return 0, false
		}
		half = true
	}
	n := 0
	for i := 0; i < len(intPart); i++ {
		c := intPart[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
		if n > 1000 {
			return 0, false
		}
	}
	out := float64(n)
	if half {
		out += 0.5
	}
	return out, true
}

func parsePositiveInt(s string) (int, bool) {
	if s == "" || len(s) > 6 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
		if n > 100000 {
			return 0, false
		}
	}
	return n, true
}

func parseFraction(s string, neg bool) (css.Length, bool) {
	slash := strings.IndexByte(s, '/')
	if slash <= 0 || slash == len(s)-1 {
		return "", false
	}
	num, ok1 := parsePositiveInt(s[:slash])
	den, ok2 := parsePositiveInt(s[slash+1:])
	if !ok1 || !ok2 || num == 0 || den == 0 || num > den || den > 12 {
		return "", false
	}
	pct := float64(num) * 100.0 / float64(den)
	if neg {
		pct = -pct
	}
	formatted := strconv.FormatFloat(pct, 'f', 6, 64)
	formatted = strings.TrimRight(formatted, "0")
	formatted = strings.TrimRight(formatted, ".")
	return css.Length(formatted + "%"), true
}

func parseGap(val string) (css.Rule, bool) {
	if strings.HasPrefix(val, "x-") {
		l, ok := parseSpacingLength(val[2:], false)
		if !ok {
			return nil, false
		}
		return css.RawDecl("column-gap", string(l)), true
	}
	if strings.HasPrefix(val, "y-") {
		l, ok := parseSpacingLength(val[2:], false)
		if !ok {
			return nil, false
		}
		return css.RawDecl("row-gap", string(l)), true
	}
	l, ok := parseSpacingLength(val, false)
	if !ok {
		return nil, false
	}
	return css.Gap(l), true
}
