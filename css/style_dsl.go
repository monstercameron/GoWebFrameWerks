package css

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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
