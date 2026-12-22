package tw

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

// parseArbitraryValue decodes a Tailwind '[...]' arbitrary value, converting
// unescaped '_' to space (while preserving '\_' as literal '_' and preserving
// '_' inside CSS custom property names in var(--foo_bar)), checking balanced
// quotes/parentheses, and validating against CSS injection via css.ValidateCSSValue.
func parseArbitraryValue(raw string) (string, bool) {
	if len(raw) < 3 || raw[0] != '[' || raw[len(raw)-1] != ']' {
		return "", false
	}
	inner := raw[1 : len(raw)-1]
	var b strings.Builder
	b.Grow(len(inner))

	var inSingle, inDouble bool
	parenDepth := 0
	inVarName := false
	varParenDepth := 0

	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c == '\\' {
			if i+1 < len(inner) && inner[i+1] == '_' {
				b.WriteByte('_')
				i++
				continue
			}
			return "", false
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			b.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			b.WriteByte(c)
			continue
		}
		if !inSingle && !inDouble {
			switch c {
			case '(':
				parenDepth++
				if i >= 3 && hasSuffixFoldASCII(inner[:i], "var") &&
					(i == 3 || !isCSSIdentByte(inner[i-4])) {
					inVarName = true
					varParenDepth = parenDepth
				}
			case ')':
				if inVarName && parenDepth == varParenDepth {
					inVarName = false
				}
				parenDepth--
				if parenDepth < 0 {
					return "", false
				}
			case ',':
				if inVarName && parenDepth == varParenDepth {
					inVarName = false
				}
			}
		}
		if c == '_' {
			if inVarName {
				b.WriteByte('_')
			} else {
				b.WriteByte(' ')
			}
			continue
		}
		b.WriteByte(c)
	}
	if inSingle || inDouble || parenDepth != 0 {
		return "", false
	}
	decoded := strings.TrimSpace(b.String())
	if decoded == "" {
		return "", false
	}
	if err := css.ValidateCSSValue(decoded); err != nil {
		return "", false
	}
	return decoded, true
}

func isCSSIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
}

func hasPrefixFoldASCII(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		a, b := s[i], prefix[i]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}

func hasSuffixFoldASCII(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	return hasPrefixFoldASCII(s[len(s)-len(suffix):], suffix)
}

func looksLikeCSSLength(val string) bool {
	if val == "" {
		return false
	}
	b0 := val[0]
	if (b0 >= '0' && b0 <= '9') || b0 == '.' {
		return true
	}
	if (b0 == '-' || b0 == '+') && len(val) > 1 && ((val[1] >= '0' && val[1] <= '9') || val[1] == '.') {
		return true
	}
	if hasPrefixFoldASCII(val, "calc(") ||
		hasPrefixFoldASCII(val, "clamp(") ||
		hasPrefixFoldASCII(val, "min(") ||
		hasPrefixFoldASCII(val, "max(") {
		return true
	}
	for _, suf := range []string{"px", "rem", "em", "%", "vw", "vh", "ch", "dvh", "svh", "lvh", "vmin", "vmax", "pt"} {
		if len(val) > len(suf) && hasSuffixFoldASCII(val, suf) {
			prev := val[len(val)-len(suf)-1]
			if prev >= '0' && prev <= '9' {
				return true
			}
		}
	}
	return false
}

func isNumericCSSValue(s string) bool {
	if s == "" {
		return false
	}
	hasDigit := false
	seenDot := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= '0' && b <= '9' {
			hasDigit = true
			continue
		}
		if b == '.' && !seenDot {
			seenDot = true
			continue
		}
		return false
	}
	return hasDigit
}

func negateArbitraryLength(arb string) string {
	if arb == "" {
		return arb
	}
	if ((arb[0] >= '0' && arb[0] <= '9') || arb[0] == '.') &&
		strings.IndexByte(arb, ' ') < 0 && strings.IndexByte(arb, '(') < 0 {
		return "-" + arb
	}
	return "calc((" + arb + ") * -1)"
}
