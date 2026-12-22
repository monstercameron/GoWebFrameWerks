package tw

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

type variantWrapper func(...css.Rule) css.Rule

func lookupVariant(name string) (variantWrapper, bool) {
	switch name {
	case "sm":
		return Sm, true
	case "md":
		return Md, true
	case "lg":
		return Lg, true
	case "xl":
		return Xl, true
	case "2xl":
		return Xl2, true
	case "dark":
		return Dark, true
	case "hover":
		return Hover, true
	case "focus":
		return Focus, true
	case "focus-visible":
		return FocusVisible, true
	case "focus-within":
		return css.FocusWithin, true
	case "active":
		return Active, true
	case "disabled":
		return Disabled, true
	case "motion-reduce":
		return css.ReducedMotion, true
	case "aria-expanded":
		return AriaExpanded, true
	case "aria-selected":
		return AriaSelected, true
	case "aria-disabled":
		return AriaDisabled, true
	case "aria-checked":
		return AriaChecked, true
	case "aria-current":
		return AriaCurrent, true
	case "aria-pressed":
		return AriaPressed, true
	case "aria-busy":
		return AriaBusy, true
	case "aria-hidden":
		return AriaHidden, true
	case "aria-readonly":
		return AriaReadOnly, true
	case "aria-required":
		return AriaRequired, true
	case "aria-invalid":
		return AriaInvalid, true
	default:
		if strings.HasPrefix(name, "aria-[") && strings.HasSuffix(name, "]") {
			return parseArbitraryAriaVariant(name)
		}
		return nil, false
	}
}

func parseArbitraryAriaVariant(raw string) (variantWrapper, bool) {
	inner := raw[len("aria-[") : len(raw)-1]
	if inner == "" {
		return nil, false
	}
	eq := strings.IndexByte(inner, '=')
	if eq < 0 {
		if !isSafeAriaAttrName(inner) {
			return nil, false
		}
		expr := "aria-" + inner
		return func(rules ...css.Rule) css.Rule {
			return css.AttrSel(expr, rules...)
		}, true
	}
	attr := inner[:eq]
	val := inner[eq+1:]
	if !isSafeAriaAttrName(attr) || val == "" {
		return nil, false
	}
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		val = val[1 : len(val)-1]
	}
	if !isSafeAriaAttrValue(val) {
		return nil, false
	}
	expr := `aria-` + attr + `="` + val + `"`
	return func(rules ...css.Rule) css.Rule {
		return css.AttrSel(expr, rules...)
	}, true
}

func isSafeAriaAttrName(s string) bool {
	if s == "" || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	hasLetter := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'a' && b <= 'z' {
			hasLetter = true
			continue
		}
		if (b >= '0' && b <= '9') || b == '-' {
			continue
		}
		return false
	}
	return hasLetter
}

func isSafeAriaAttrValue(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		isAlpha := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		isDigit := b >= '0' && b <= '9'
		if !isAlpha && !isDigit && b != '-' && b != '_' && b != '.' {
			return false
		}
	}
	return true
}
