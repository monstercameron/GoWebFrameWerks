package css

import (
	"math"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

type ruleAccumulator struct {
	baseDecls []declRule
	variants  []compiledVariant
}

func (a *ruleAccumulator) addDecl(d declRule) {
	a.baseDecls = upsertDecl(a.baseDecls, d)
}

func (a *ruleAccumulator) addDecls(decls []declRule) {
	for _, d := range decls {
		a.baseDecls = upsertDecl(a.baseDecls, d)
	}
}

func (a *ruleAccumulator) addDeclsKeepDup(decls []declRule) {
	a.baseDecls = mergeDeclsKeepDup(a.baseDecls, decls)
}

func mergeDeclsKeepDup(dst, src []declRule) []declRule {
	if len(src) == 0 {
		return dst
	}
	cleared := make(map[string]bool, len(src))
	for _, d := range src {
		if !cleared[d.prop] {
			cleared[d.prop] = true
			dst = removeProp(dst, d.prop)
		}
		if hasExactDecl(dst, d) {
			continue
		}
		dst = append(dst, d)
	}
	return dst
}

func removeProp(decls []declRule, prop string) []declRule {
	w := 0
	for _, d := range decls {
		if d.prop != prop {
			decls[w] = d
			w++
		}
	}
	return decls[:w]
}

func hasExactDecl(decls []declRule, d declRule) bool {
	for _, x := range decls {
		if x.prop == d.prop && x.val == d.val {
			return true
		}
	}
	return false
}

func (a *ruleAccumulator) addVariant(atRules []string, suffix string, disabled bool, decls []declRule) {
	a.addVariantMode(atRules, suffix, disabled, decls, false)
}

func (a *ruleAccumulator) addVariantMode(atRules []string, suffix string, disabled bool, decls []declRule, keepDup bool) {
	if len(decls) == 0 {
		return
	}
	for i := range a.variants {
		v := &a.variants[i]
		if v.suffix == suffix && v.disabled == disabled && equalStrings(v.atRules, atRules) {
			if keepDup {
				v.decls = mergeDeclsKeepDup(v.decls, decls)
			} else {
				for _, d := range decls {
					v.decls = upsertDecl(v.decls, d)
				}
			}
			return
		}
	}
	cpAt := make([]string, len(atRules))
	copy(cpAt, atRules)
	var merged []declRule
	if keepDup {
		merged = mergeDeclsKeepDup(merged, decls)
	} else {
		for _, d := range decls {
			merged = upsertDecl(merged, d)
		}
	}
	a.variants = append(a.variants, compiledVariant{
		atRules:  cpAt,
		suffix:   suffix,
		disabled: disabled,
		decls:    merged,
	})
}

func upsertDecl(decls []declRule, d declRule) []declRule {
	w := 0
	found := false
	for _, cur := range decls {
		if cur.prop == d.prop {
			found = true
			continue
		}
		decls[w] = cur
		w++
	}
	if found {
		return append(decls[:w], d)
	}
	return append(decls, d)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (a *ruleAccumulator) collect(atRules []string, suffix string, disabled bool, rules []Rule) {
	for _, r := range rules {
		if r == nil {
			continue
		}
		switch v := r.(type) {
		case declRule:
			if len(atRules) == 0 && suffix == "" && !disabled {
				a.addDecl(v)
			} else {
				a.addVariant(atRules, suffix, disabled, []declRule{v})
			}
		case multiDeclRule:
			if len(atRules) == 0 && suffix == "" && !disabled {
				if v.keepDuplicates {
					a.addDeclsKeepDup(v.decls)
				} else {
					a.addDecls(v.decls)
				}
			} else {
				a.addVariantMode(atRules, suffix, disabled, v.decls, v.keepDuplicates)
			}
		case *sheet:
			if len(atRules) == 0 && suffix == "" && !disabled {
				a.addDecls(v.baseDecls)
			} else {
				a.addVariant(atRules, suffix, disabled, v.baseDecls)
			}
			for _, sv := range v.variants {
				mergedAt := make([]string, 0, len(atRules)+len(sv.atRules))
				mergedAt = append(mergedAt, atRules...)
				mergedAt = append(mergedAt, sv.atRules...)
				a.addVariant(mergedAt, suffix+sv.suffix, disabled || sv.disabled, sv.decls)
			}
		case variantRule:
			nextAt := atRules
			if v.atRule != "" {
				nextAt = make([]string, len(atRules)+1)
				copy(nextAt, atRules)
				nextAt[len(atRules)] = v.atRule
			}
			a.collect(nextAt, suffix+v.suffix, disabled || v.disabled, v.rules)
		default:
			panic(errcode.New(errcode.SecRawCSSEscape, "unsupported css.Rule implementation", nil))
		}
	}
}

func compileSheet(baseLayer, stateLayer, disabledLayer Layer, rules []Rule) *sheet {
	var acc ruleAccumulator
	acc.collect(nil, "", false, rules)
	out := finalizeSheet(baseLayer, stateLayer, disabledLayer, &acc)
	if devhook.Enabled {
		recordClass(baseLayer, out, sheetParts(nil, rules))
	}
	return out
}

func finalizeSheet(baseLayer, stateLayer, disabledLayer Layer, acc *ruleAccumulator) *sheet {
	sortResponsiveVariants(acc.variants)

	var sig strings.Builder
	sig.WriteString(baseLayer.String())
	sig.WriteByte('|')
	writeDecls(&sig, acc.baseDecls)
	for _, v := range acc.variants {
		sig.WriteByte('|')
		if v.disabled {
			sig.WriteString(disabledLayer.String())
		} else {
			sig.WriteString(stateLayer.String())
		}
		sig.WriteByte(':')
		for _, at := range v.atRules {
			sig.WriteString(at)
			sig.WriteByte('{')
		}
		sig.WriteString(v.suffix)
		sig.WriteByte('{')
		writeDecls(&sig, v.decls)
		sig.WriteByte('}')
		for range v.atRules {
			sig.WriteByte('}')
		}
	}

	className := hashRule(sig.String())
	entries := make([]view.StyleRuleEntry, 0, 1+len(acc.variants))

	if len(acc.baseDecls) > 0 {
		var b strings.Builder
		b.WriteByte('.')
		b.WriteString(className)
		b.WriteByte('{')
		writeDecls(&b, acc.baseDecls)
		b.WriteByte('}')
		cssText := EscapeCSS(b.String())
		entries = append(entries, view.StyleRuleEntry{
			Hash:  className,
			Layer: baseLayer.String(),
			CSS:   cssText,
		})
	}

	for _, v := range acc.variants {
		if len(v.decls) == 0 {
			continue
		}
		layer := stateLayer.String()
		if v.disabled {
			layer = disabledLayer.String()
		}
		var b strings.Builder
		for _, at := range v.atRules {
			b.WriteString(at)
			b.WriteByte('{')
		}
		b.WriteByte('.')
		b.WriteString(className)
		b.WriteString(v.suffix)
		b.WriteByte('{')
		writeDecls(&b, v.decls)
		b.WriteByte('}')
		for range v.atRules {
			b.WriteByte('}')
		}
		cssText := EscapeCSS(b.String())
		entries = append(entries, view.StyleRuleEntry{
			Hash:  hashRule(layer + "|" + cssText),
			Layer: layer,
			CSS:   cssText,
		})
	}

	return &sheet{
		StaticStyle: view.StaticStyle{
			ClassName: className,
			Entries:   entries,
		},
		baseDecls: acc.baseDecls,
		variants:  acc.variants,
	}
}

func sortResponsiveVariants(variants []compiledVariant) {
	if len(variants) < 2 {
		return
	}
	// Stable insertion sort placing non-min-width variants first (preserving
	// source order), followed by @media (min-width: ...px) variants in ascending
	// pixel-width order (preserving source order on equal widths).
	for i := 1; i < len(variants); i++ {
		cur := variants[i]
		curPx, curHas := variantMinWidthPx(cur.atRules)
		j := i - 1
		for j >= 0 {
			prevPx, prevHas := variantMinWidthPx(variants[j].atRules)
			shouldSwap := false
			if prevHas && !curHas {
				shouldSwap = true
			} else if prevHas && curHas && prevPx > curPx {
				shouldSwap = true
			}
			if !shouldSwap {
				break
			}
			variants[j+1] = variants[j]
			j--
		}
		variants[j+1] = cur
	}
}

func variantMinWidthPx(atRules []string) (float64, bool) {
	var maxPx float64
	found := false
	for _, at := range atRules {
		if px, ok := parseMediaMinWidthPx(at); ok {
			if !found || px > maxPx {
				maxPx = px
				found = true
			}
		}
	}
	return maxPx, found
}

func parseMediaMinWidthPx(atRule string) (float64, bool) {
	s := trimASCIIWS(atRule)
	if !hasPrefixFoldASCII(s, "@media") {
		return 0, false
	}
	s = trimASCIIWS(s[len("@media"):])
	if len(s) < 2 || s[0] != '(' || s[len(s)-1] != ')' {
		return 0, false
	}
	inner := trimASCIIWS(s[1 : len(s)-1])
	if !hasPrefixFoldASCII(inner, "min-width") {
		return 0, false
	}
	rest := trimASCIIWS(inner[len("min-width"):])
	if len(rest) == 0 || rest[0] != ':' {
		return 0, false
	}
	rest = trimASCIIWS(rest[1:])
	if len(rest) < 3 || !hasPrefixFoldASCII(rest[len(rest)-2:], "px") {
		return 0, false
	}
	numStr := trimASCIIWS(rest[:len(rest)-2])
	if numStr == "" {
		return 0, false
	}
	px, ok := parseNonNegFloatASCII(numStr)
	if !ok || math.IsNaN(px) || math.IsInf(px, 0) || px < 0 {
		return 0, false
	}
	return px, true
}

// parseNonNegFloatASCII parses a non-negative ASCII decimal number (with
// optional fractional part and optional scientific exponent) without calling
// strconv.ParseFloat, avoiding float-parser and strconv.NumError/IsPrint
// Unicode tables in js/wasm binaries.
func parseNonNegFloatASCII(s string) (float64, bool) {
	n := len(s)
	if n == 0 {
		return 0, false
	}
	i := 0
	if s[i] == '+' {
		i++
		if i == n {
			return 0, false
		}
	}
	var val float64
	hasDigits := false
	for i < n && s[i] >= '0' && s[i] <= '9' {
		hasDigits = true
		val = val*10 + float64(s[i]-'0')
		i++
	}
	if i < n && s[i] == '.' {
		i++
		scale := 0.1
		for i < n && s[i] >= '0' && s[i] <= '9' {
			hasDigits = true
			val += float64(s[i]-'0') * scale
			scale *= 0.1
			i++
		}
	}
	if !hasDigits {
		return 0, false
	}
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		i++
		expNeg := false
		if i < n && (s[i] == '+' || s[i] == '-') {
			expNeg = s[i] == '-'
			i++
		}
		exp := 0
		hasExpDigits := false
		for i < n && s[i] >= '0' && s[i] <= '9' {
			hasExpDigits = true
			if exp < 1000 {
				exp = exp*10 + int(s[i]-'0')
			}
			i++
		}
		if !hasExpDigits {
			return 0, false
		}
		if val != 0 {
			if expNeg {
				if exp > 325 {
					val = 0
				} else {
					for k := 0; k < exp; k++ {
						val /= 10
					}
				}
			} else {
				if exp > 308 {
					return 0, false
				}
				for k := 0; k < exp; k++ {
					val *= 10
				}
			}
		}
	}
	if i != n || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0, false
	}
	return val, true
}

func writeDecls(b *strings.Builder, decls []declRule) {
	for i, d := range decls {
		if i > 0 {
			b.WriteByte(';')
		}
		b.WriteString(d.prop)
		b.WriteByte(':')
		b.WriteString(d.val)
	}
}
