//go:build js && wasm

package intl

import (
	"syscall/js"
	"time"
)

// tryJS runs fn and reports false when a JavaScript call threw. Intl
// constructors and methods throw RangeError or TypeError for invalid locale
// tags and options; the exception must not escape as a Go panic, so callers
// fall back to the pure-Go formatter that the native build also uses.
func tryJS(fn func() (string, bool)) (out string, ok bool) {
	defer func() {
		if recover() != nil {
			out, ok = "", false
		}
	}()
	return fn()
}

// maxCachedFormatters bounds each formatter cache. An application uses a
// handful of locales and option sets, so the bound is only a safety net.
const maxCachedFormatters = 64

// Constructing an Intl formatter costs far more than calling one, and a screen
// that shows live figures formats many times a second, so each formatter is
// built once for its locale and options and reused. A constructor that throws
// is never stored: the call falls back to the pure-Go result every time. The
// maps are only touched from the single wasm thread.
type (
	numberKey struct {
		locale string
		opts   NumberOptions
	}
	dateKey struct {
		locale string
		opts   DateTimeOptions
	}
)

var (
	numberFormats = map[numberKey]js.Value{}
	dateFormats   = map[dateKey]js.Value{}
	pluralRules   = map[string]js.Value{}
)

// FormatNumber formats v using the browser's Intl.NumberFormat. Invalid locales
// or options fall back to the same result the native build returns.
func FormatNumber(locale string, v float64, opts NumberOptions) string {
	if s, ok := tryJS(func() (string, bool) { return formatNumberJS(locale, v, opts) }); ok {
		return s
	}
	return formatNumberFallback(locale, v, opts)
}

func formatNumberJS(locale string, v float64, opts NumberOptions) (string, bool) {
	intlObj := js.Global().Get("Intl")
	if intlObj.IsUndefined() || intlObj.IsNull() {
		return "", false
	}
	key := numberKey{locale, opts}
	nf, hit := numberFormats[key]
	if !hit {
		jsOpts := js.Global().Get("Object").New()
		if opts.Style != "" {
			jsOpts.Set("style", opts.Style)
		}
		if opts.Currency != "" {
			jsOpts.Set("currency", opts.Currency)
		}
		if opts.MinimumFractionDigits > 0 || opts.MaximumFractionDigits > 0 {
			if opts.MinimumFractionDigits > 0 {
				jsOpts.Set("minimumFractionDigits", opts.MinimumFractionDigits)
			}
			if opts.MaximumFractionDigits > 0 {
				jsOpts.Set("maximumFractionDigits", opts.MaximumFractionDigits)
			}
		}
		if opts.DisableGrouping {
			jsOpts.Set("useGrouping", false)
		}
		nf = intlObj.Get("NumberFormat").New(localeArg(locale), jsOpts)
		if len(numberFormats) >= maxCachedFormatters {
			clear(numberFormats)
		}
		numberFormats[key] = nf
	}
	return nf.Call("format", v).String(), true
}

// FormatDateTime formats t using the browser's Intl.DateTimeFormat. Invalid
// locales, options, or time zones fall back to the native result.
func FormatDateTime(locale string, t time.Time, opts DateTimeOptions) string {
	if s, ok := tryJS(func() (string, bool) { return formatDateTimeJS(locale, t, opts) }); ok {
		return s
	}
	return formatDateTimeFallback(locale, t, opts)
}

func formatDateTimeJS(locale string, t time.Time, opts DateTimeOptions) (string, bool) {
	intlObj := js.Global().Get("Intl")
	if intlObj.IsUndefined() || intlObj.IsNull() {
		return "", false
	}
	key := dateKey{locale, opts}
	df, hit := dateFormats[key]
	if !hit {
		jsOpts := js.Global().Get("Object").New()
		// Component fields replace the style options: the browser throws when
		// they are combined, so the same layout is built from the components.
		if c := opts.components(); c.any() {
			setIfSet(jsOpts, "year", string(c.year))
			setIfSet(jsOpts, "month", string(c.month))
			setIfSet(jsOpts, "day", string(c.day))
			setIfSet(jsOpts, "weekday", string(c.weekday))
		} else {
			setIfSet(jsOpts, "dateStyle", opts.DateStyle)
			setIfSet(jsOpts, "timeStyle", opts.TimeStyle)
			setIfSet(jsOpts, "hourCycle", opts.HourCycle)
		}
		setIfSet(jsOpts, "timeZone", opts.TimeZone)
		df = intlObj.Get("DateTimeFormat").New(localeArg(locale), jsOpts)
		if len(dateFormats) >= maxCachedFormatters {
			clear(dateFormats)
		}
		dateFormats[key] = df
	}
	jsDate := js.Global().Get("Date").New(float64(t.UnixMilli()))
	return df.Call("format", jsDate).String(), true
}

// jsRelativeTimeUnits lists the units accepted by Intl.RelativeTimeFormat, both
// singular and plural. Anything else would make the JavaScript call throw.
var jsRelativeTimeUnits = [...]RelativeTimeUnit{
	UnitSecond, UnitMinute, UnitHour, UnitDay, UnitWeek, UnitMonth, UnitQuarter, UnitYear,
	"seconds", "minutes", "hours", "days", "weeks", "months", "quarters", "years",
}

func isJSRelativeTimeUnit(unit RelativeTimeUnit) bool {
	for _, u := range jsRelativeTimeUnits {
		if u == unit {
			return true
		}
	}
	return false
}

// FormatRelativeTime formats value and unit using the browser's
// Intl.RelativeTimeFormat. Units the engine does not know, such as "century",
// are rendered by the pure-Go fallback instead of throwing.
func FormatRelativeTime(locale string, value float64, unit RelativeTimeUnit) string {
	if unit == "" {
		unit = UnitSecond
	}
	if isJSRelativeTimeUnit(unit) {
		if s, ok := tryJS(func() (string, bool) { return formatRelativeTimeJS(locale, value, unit) }); ok {
			return s
		}
	}
	return formatRelativeTimeFallback(locale, value, unit)
}

func formatRelativeTimeJS(locale string, value float64, unit RelativeTimeUnit) (string, bool) {
	intlObj := js.Global().Get("Intl")
	if intlObj.IsUndefined() || intlObj.IsNull() {
		return "", false
	}
	rtf := intlObj.Get("RelativeTimeFormat").New(localeArg(locale))
	return rtf.Call("format", value, string(unit)).String(), true
}

// PluralRule returns the CLDR plural category for n using Intl.PluralRules,
// falling back to the pure-Go rules when the engine is missing or rejects locale.
func PluralRule(locale string, n float64) PluralCategory {
	if s, ok := tryJS(func() (string, bool) { return pluralRuleJS(locale, n) }); ok {
		return PluralCategory(s)
	}
	return pluralRuleFallback(locale, n)
}

func pluralRuleJS(locale string, n float64) (string, bool) {
	intlObj := js.Global().Get("Intl")
	if intlObj.IsUndefined() || intlObj.IsNull() {
		return "", false
	}
	pr, hit := pluralRules[locale]
	if !hit {
		pr = intlObj.Get("PluralRules").New(localeArg(locale))
		if len(pluralRules) >= maxCachedFormatters {
			clear(pluralRules)
		}
		pluralRules[locale] = pr
	}
	res := pr.Call("select", n).String()
	return res, res != ""
}

// OrdinalRule returns the CLDR ordinal plural category for n using
// Intl.PluralRules with { type: "ordinal" }, falling back to the
// deterministic native rule if Intl.PluralRules is unavailable or throws.
func OrdinalRule(locale string, n float64) PluralCategory {
	var cat PluralCategory
	ok := false
	func() {
		defer func() {
			if recover() != nil {
				ok = false
			}
		}()
		intlObj := js.Global().Get("Intl")
		if intlObj.IsUndefined() || intlObj.IsNull() {
			return
		}
		prCtor := intlObj.Get("PluralRules")
		if prCtor.IsUndefined() || prCtor.IsNull() {
			return
		}
		jsOpts := js.Global().Get("Object").New()
		jsOpts.Set("type", "ordinal")
		pr := prCtor.New(localeArg(locale), jsOpts)
		res := pr.Call("select", n).String()
		if res != "" {
			cat = PluralCategory(res)
			ok = true
		}
	}()
	if ok {
		return cat
	}
	return ordinalRuleFallback(locale, n)
}

// setIfSet copies a non-empty string option onto a JavaScript options object.
func setIfSet(obj js.Value, key, value string) {
	if value != "" {
		obj.Set(key, value)
	}
}

func localeArg(locale string) any {
	if locale == "" {
		return js.Undefined()
	}
	return locale
}
