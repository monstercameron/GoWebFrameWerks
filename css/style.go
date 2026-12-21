package css

import (
	"math"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ruleItemMarker embeds a concrete view.Item so uncompiled Rule values
// (declRule, multiDeclRule, variantRule) satisfy view.Item / view.StyleItem
// directly without satisfying view.Node or matching view.ExternalClassItem.
type ruleItemMarker struct {
	view.ExternalClassItem
}

type declRule struct {
	ruleItemMarker
	prop string
	val  string
}

func (declRule) cssRule() {}

func (r declRule) StyleClassName() string {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.ClassName
}

func (r declRule) StyleEntries() []view.StyleRuleEntry {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.Entries
}

type multiDeclRule struct {
	ruleItemMarker
	decls []declRule
}

func (multiDeclRule) cssRule() {}

func (r multiDeclRule) StyleClassName() string {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.ClassName
}

func (r multiDeclRule) StyleEntries() []view.StyleRuleEntry {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.Entries
}

type variantRule struct {
	ruleItemMarker
	suffix   string
	atRule   string
	disabled bool
	rules    []Rule
}

func (variantRule) cssRule() {}

func (r variantRule) StyleClassName() string {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.ClassName
}

func (r variantRule) StyleEntries() []view.StyleRuleEntry {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.Entries
}

type compiledVariant struct {
	atRules  []string
	suffix   string
	disabled bool
	decls    []declRule
}

type sheet struct {
	view.StaticStyle
	baseDecls []declRule
	variants  []compiledVariant
}

func (*sheet) cssRule() {}

// ClassName returns the deterministic hashed class name for this sheet.
func (s *sheet) ClassName() string { return s.StaticStyle.ClassName }

// Style compiles one or more Rules (declarations, variants, or nested Sheets)
// into an immutable Sheet with a deterministic 64-bit FNV-1a class name.
// Static declarations merge last-write-wins into @layer fw-base, pseudo-state
// and media/container variants route to @layer fw-base-state, and Disabled
// variants route to @layer fw-disabled.
func Style(rules ...Rule) Sheet {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, rules)
}

// MergeSheets merges multiple static view.StyleItem values on one element
// last-write-wins into a single deterministic class and rule entry list.
func MergeSheets(sheets ...view.StyleItem) (string, []view.StyleRuleEntry) {
	var nonNil []view.StyleItem
	for _, item := range sheets {
		if item != nil {
			nonNil = append(nonNil, item)
		}
	}
	if len(nonNil) == 0 {
		return "", nil
	}
	if len(nonNil) == 1 {
		switch s := nonNil[0].(type) {
		case declRule:
			compiled := compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{s})
			return compiled.StaticStyle.ClassName, compiled.StaticStyle.Entries
		case multiDeclRule:
			compiled := compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{s})
			return compiled.StaticStyle.ClassName, compiled.StaticStyle.Entries
		case variantRule:
			compiled := compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{s})
			return compiled.StaticStyle.ClassName, compiled.StaticStyle.Entries
		}
		return nonNil[0].StyleClassName(), nonNil[0].StyleEntries()
	}

	var acc ruleAccumulator
	for _, item := range nonNil {
		switch s := item.(type) {
		case *sheet:
			acc.addDecls(s.baseDecls)
			for _, v := range s.variants {
				acc.addVariant(v.atRules, v.suffix, v.disabled, v.decls)
			}
		case declRule:
			acc.addDecl(s)
		case multiDeclRule:
			acc.addDecls(s.decls)
		case variantRule:
			acc.collect(nil, "", false, []Rule{s})
		default:
			cls := item.StyleClassName()
			for _, e := range item.StyleEntries() {
				atRules, suffix, disabled, decls, ok := parseStyleRuleEntry(cls, e)
				if !ok {
					continue
				}
				isStateLayer := e.Layer == LayerBaseState.String() || e.Layer == LayerWhenState.String()
				if disabled || isStateLayer || len(atRules) > 0 || suffix != "" {
					acc.addVariant(atRules, suffix, disabled, decls)
				} else {
					acc.addDecls(decls)
				}
			}
		}
	}
	merged := finalizeSheet(LayerBase, LayerBaseState, LayerDisabled, &acc)
	if devhook.Enabled && !devhook.HasStyleParts(merged.StaticStyle.ClassName) {
		parts := make([]string, 0, len(nonNil))
		for _, item := range nonNil {
			parts = append(parts, item.StyleClassName())
		}
		recordClass(LayerBase, merged, parts)
	}
	return merged.StaticStyle.ClassName, merged.StaticStyle.Entries
}

// When creates a reactive conditional style item targeting @layer fw-when
// (with nested pseudo-states in @layer fw-when-state and Disabled in @layer fw-disabled).
func When(cond rx.Getter[bool], rules ...Rule) view.Item {
	s := compileSheet(LayerWhen, LayerWhenState, LayerDisabled, rules)
	return view.DynamicStyleItem{
		ClassName: s.StaticStyle.ClassName,
		Entries:   s.StaticStyle.Entries,
		When: func(t view.TrackToken) bool {
			if cond == nil {
				return false
			}
			tr, _ := t.(*rx.Track)
			return cond(tr)
		},
	}
}

// MaxWhenSublayer is the maximum priority sublayer index pre-declared in
// LayerPrelude for css.When items (p0 through p7). Priorities passed to
// WithWhenSublayer are clamped to [0, MaxWhenSublayer] so runtime insertRule
// never creates an undeclared @layer after fw-disabled.
const MaxWhenSublayer = 7

// WithWhenSublayer rewrites fw-when and fw-when-state entries to ordered sublayers
// (fw-when.p<priority>, fw-when-state.p<priority>) so multiple css.When items on
// one element resolve deterministically in source order. Priority is clamped to
// [0, MaxWhenSublayer].
func WithWhenSublayer(entries []view.StyleRuleEntry, priority int) []view.StyleRuleEntry {
	if len(entries) == 0 {
		return nil
	}
	if priority < 0 {
		priority = 0
	} else if priority > MaxWhenSublayer {
		priority = MaxWhenSublayer
	}
	pStr := strconv.Itoa(priority)
	out := make([]view.StyleRuleEntry, len(entries))
	for i, e := range entries {
		switch e.Layer {
		case "fw-when":
			e.Layer = "fw-when.p" + pStr
			e.Hash = hashRule(e.Layer + "|" + e.CSS)
		case "fw-when-state":
			e.Layer = "fw-when-state.p" + pStr
			e.Hash = hashRule(e.Layer + "|" + e.CSS)
		}
		out[i] = e
	}
	return out
}

// BindPx binds a reactive float64 getter to a CSS custom property formatted in px.
func BindPx(varName string, fn rx.Getter[float64]) view.Item {
	mustValidVarName(varName)
	return view.DynamicCSSVarItem{
		VarName: varName,
		Eval: func(t view.TrackToken) string {
			if fn == nil {
				return "0px"
			}
			tr, _ := t.(*rx.Track)
			return formatFloat(fn(tr)) + "px"
		},
	}
}

// BindPercent binds a reactive float64 getter to a CSS custom property formatted in %.
func BindPercent(varName string, fn rx.Getter[float64]) view.Item {
	mustValidVarName(varName)
	return view.DynamicCSSVarItem{
		VarName: varName,
		Eval: func(t view.TrackToken) string {
			if fn == nil {
				return "0%"
			}
			tr, _ := t.(*rx.Track)
			return formatFloat(fn(tr)) + "%"
		},
	}
}

// BindProp binds a reactive string getter to a CSS custom property after
// validating both varName and every produced value against CSS injection.
func BindProp(varName string, fn rx.Getter[string]) view.Item {
	mustValidVarName(varName)
	return view.DynamicCSSVarItem{
		VarName: varName,
		Eval: func(t view.TrackToken) string {
			if fn == nil {
				return ""
			}
			tr, _ := t.(*rx.Track)
			val := fn(tr)
			// Why: validate once and return the raw value. Escaping here would make
			// Sink.AddVarRule re-validate the backslash and panic; AddVarRule escapes
			// the whole rule itself.
			mustValidCSSValue(val)
			return val
		},
	}
}

// RawDecl creates an auditable raw CSS declaration after validating prop and val
// against CSS injection payloads (';', '{', '}', '</style', unbalanced quotes, 'url(').
func RawDecl(prop, val string) Rule {
	if err := validatePropName(prop); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
	mustValidCSSValue(val)
	return declRule{prop: prop, val: val}
}

// UnsafeExternalClass attaches an external unlayered class name (auditable escape hatch).
func UnsafeExternalClass(className string) view.Item {
	return view.ExternalClassItem{ClassName: className}
}

// Hover applies rules on :hover in @layer fw-base-state (or fw-when-state).
func Hover(rules ...Rule) Rule {
	return variantRule{suffix: ":hover", rules: rules}
}

// RangeThumbWebKit applies rules to the WebKit/Blink range input thumb.
func RangeThumbWebKit(rules ...Rule) Rule {
	return variantRule{suffix: "::-webkit-slider-thumb", rules: rules}
}

// RangeTrackWebKit applies rules to the WebKit/Blink range input track.
func RangeTrackWebKit(rules ...Rule) Rule {
	return variantRule{suffix: "::-webkit-slider-runnable-track", rules: rules}
}

// RangeThumbGecko applies rules to the Gecko range input thumb.
func RangeThumbGecko(rules ...Rule) Rule {
	return variantRule{suffix: "::-moz-range-thumb", rules: rules}
}

// RangeTrackGecko applies rules to the Gecko range input track.
func RangeTrackGecko(rules ...Rule) Rule {
	return variantRule{suffix: "::-moz-range-track", rules: rules}
}

// RangeProgressGecko applies rules to the filled part of a Gecko range input
// track. WebKit and Blink have no equivalent pseudo-element.
func RangeProgressGecko(rules ...Rule) Rule {
	return variantRule{suffix: "::-moz-range-progress", rules: rules}
}

// Active applies rules on :active in @layer fw-base-state (or fw-when-state).
func Active(rules ...Rule) Rule {
	return variantRule{suffix: ":active", rules: rules}
}

// Focus applies rules on :focus in @layer fw-base-state (or fw-when-state).
func Focus(rules ...Rule) Rule {
	return variantRule{suffix: ":focus", rules: rules}
}

// FocusVisible applies rules on :focus-visible in @layer fw-base-state (or fw-when-state).
func FocusVisible(rules ...Rule) Rule {
	return variantRule{suffix: ":focus-visible", rules: rules}
}

// FocusWithin applies rules on :focus-within in @layer fw-base-state (or fw-when-state).
func FocusWithin(rules ...Rule) Rule {
	return variantRule{suffix: ":focus-within", rules: rules}
}

// Disabled applies rules on :disabled and always routes to @layer fw-disabled.
func Disabled(rules ...Rule) Rule {
	return variantRule{suffix: ":disabled", disabled: true, rules: rules}
}

// Before applies rules on ::before in @layer fw-base-state (or fw-when-state).
func Before(rules ...Rule) Rule {
	return variantRule{suffix: "::before", rules: rules}
}

// After applies rules on ::after in @layer fw-base-state (or fw-when-state).
func After(rules ...Rule) Rule {
	return variantRule{suffix: "::after", rules: rules}
}

// Dark applies rules inside @media (prefers-color-scheme: dark).
func Dark(rules ...Rule) Rule {
	return variantRule{atRule: "@media (prefers-color-scheme: dark)", rules: rules}
}

// ReducedMotion applies rules inside @media (prefers-reduced-motion: reduce).
func ReducedMotion(rules ...Rule) Rule {
	return variantRule{atRule: "@media (prefers-reduced-motion: reduce)", rules: rules}
}

// AttrSel applies rules when the element matches the attribute selector expr
// (e.g. `data-state="open"` or `[aria-expanded="true"]`).
// Nest AttrSel calls to require multiple attribute tests on the same element;
// for example, AttrSel(`[data-size=sm]`, AttrSel(`[aria-pressed=true]`, r))
// compiles both tests as one selector. Each call still accepts one attribute
// selector, not a comma-separated selector list.
func AttrSel(attrExpr string, rules ...Rule) Rule {
	sel, err := normalizeAttrSel(attrExpr)
	if err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
	return variantRule{suffix: sel, rules: rules}
}

// Media applies rules inside an @media query block.
func Media(query string, rules ...Rule) Rule {
	if err := validateSelectorOrQuery(query); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
	return variantRule{atRule: "@media " + query, rules: rules}
}

// Container applies rules inside an @container query block.
func Container(query string, rules ...Rule) Rule {
	if err := validateSelectorOrQuery(query); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
	return variantRule{atRule: "@container " + query, rules: rules}
}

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

func (a *ruleAccumulator) addVariant(atRules []string, suffix string, disabled bool, decls []declRule) {
	if len(decls) == 0 {
		return
	}
	for i := range a.variants {
		v := &a.variants[i]
		if v.suffix == suffix && v.disabled == disabled && equalStrings(v.atRules, atRules) {
			for _, d := range decls {
				v.decls = upsertDecl(v.decls, d)
			}
			return
		}
	}
	cpAt := make([]string, len(atRules))
	copy(cpAt, atRules)
	var merged []declRule
	for _, d := range decls {
		merged = upsertDecl(merged, d)
	}
	a.variants = append(a.variants, compiledVariant{
		atRules:  cpAt,
		suffix:   suffix,
		disabled: disabled,
		decls:    merged,
	})
}

func upsertDecl(decls []declRule, d declRule) []declRule {
	for i := range decls {
		if decls[i].prop == d.prop {
			copy(decls[i:], decls[i+1:])
			decls[len(decls)-1] = d
			return decls
		}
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
				a.addDecls(v.decls)
			} else {
				a.addVariant(atRules, suffix, disabled, v.decls)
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

func parseStyleRuleEntry(className string, e view.StyleRuleEntry) (atRules []string, suffix string, disabled bool, decls []declRule, ok bool) {
	s := strings.TrimSpace(e.CSS)
	for strings.HasPrefix(s, "@") {
		openIdx := indexByteOutsideQuotes(s, '{')
		if openIdx <= 0 {
			return nil, "", false, nil, false
		}
		closeIdx := findMatchingBrace(s, openIdx)
		if closeIdx < 0 || strings.TrimSpace(s[closeIdx+1:]) != "" {
			return nil, "", false, nil, false
		}
		atRule := strings.TrimSpace(s[:openIdx])
		if atRule == "" {
			return nil, "", false, nil, false
		}
		atRules = append(atRules, atRule)
		s = strings.TrimSpace(s[openIdx+1 : closeIdx])
	}

	openIdx := indexByteOutsideQuotes(s, '{')
	if openIdx < 0 {
		return nil, "", false, nil, false
	}
	closeIdx := findMatchingBrace(s, openIdx)
	if closeIdx <= openIdx+1 || strings.TrimSpace(s[closeIdx+1:]) != "" {
		return nil, "", false, nil, false
	}

	sel := strings.TrimSpace(s[:openIdx])
	body := s[openIdx+1 : closeIdx]
	if indexByteOutsideQuotes(body, '{') >= 0 || indexByteOutsideQuotes(body, '}') >= 0 {
		return nil, "", false, nil, false
	}

	decls = parseCSSDeclBody(body)
	if len(decls) == 0 {
		return nil, "", false, nil, false
	}

	suffix = extractSelectorSuffix(sel, className)
	disabled = e.Layer == LayerDisabled.String()
	if disabled && suffix == "" {
		suffix = ":disabled"
	}
	return atRules, suffix, disabled, decls, true
}

func extractSelectorSuffix(sel, className string) string {
	if sel == "" {
		return ""
	}
	if className != "" {
		prefix := "." + className
		if strings.HasPrefix(sel, prefix) {
			return sel[len(prefix):]
		}
	}
	if sel[0] == '.' {
		i := 1
		for i < len(sel) {
			b := sel[i]
			isIdent := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
			if !isIdent {
				break
			}
			i++
		}
		return sel[i:]
	}
	return ""
}

func parseCSSDeclBody(body string) []declRule {
	var out []declRule
	var inSingle, inDouble bool
	start := 0
	for i := 0; i <= len(body); i++ {
		if i < len(body) {
			switch body[i] {
			case '\'':
				if !inDouble {
					inSingle = !inSingle
				}
				continue
			case '"':
				if !inSingle {
					inDouble = !inDouble
				}
				continue
			case ';':
				if inSingle || inDouble {
					continue
				}
			default:
				continue
			}
		}
		p := strings.TrimSpace(body[start:i])
		start = i + 1
		if p == "" {
			continue
		}
		colon := strings.IndexByte(p, ':')
		if colon <= 0 {
			continue
		}
		prop := strings.TrimSpace(p[:colon])
		val := strings.TrimSpace(p[colon+1:])
		if prop != "" && val != "" {
			out = append(out, declRule{prop: prop, val: val})
		}
	}
	return out
}

func indexByteOutsideQuotes(s string, target byte) int {
	var inSingle, inDouble bool
	for i := 0; i < len(s); i++ {
		b := s[i]
		switch b {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		default:
			if b == target && !inSingle && !inDouble {
				return i
			}
		}
	}
	return -1
}

func findMatchingBrace(s string, openIdx int) int {
	var inSingle, inDouble bool
	depth := 0
	for i := openIdx; i < len(s); i++ {
		b := s[i]
		switch b {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '{':
			if !inSingle && !inDouble {
				depth++
			}
		case '}':
			if !inSingle && !inDouble {
				depth--
				if depth == 0 {
					return i
				}
			}
		}
	}
	return -1
}
