//go:build js && wasm

package intl

import (
	"strconv"
	"syscall/js"
	"time"
)

// FormatNumber formats v using the browser's Intl.NumberFormat.
func FormatNumber(locale string, v float64, opts NumberOptions) string {
	intlObj := js.Global().Get("Intl")
	if intlObj.IsUndefined() || intlObj.IsNull() {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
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
	nf := intlObj.Get("NumberFormat").New(localeArg(locale), jsOpts)
	return nf.Call("format", v).String()
}

// FormatDateTime formats t using the browser's Intl.DateTimeFormat.
func FormatDateTime(locale string, t time.Time, opts DateTimeOptions) string {
	intlObj := js.Global().Get("Intl")
	if intlObj.IsUndefined() || intlObj.IsNull() {
		return t.Format(time.RFC3339)
	}
	jsOpts := js.Global().Get("Object").New()
	if opts.DateStyle != "" {
		jsOpts.Set("dateStyle", opts.DateStyle)
	}
	if opts.TimeStyle != "" {
		jsOpts.Set("timeStyle", opts.TimeStyle)
	}
	if opts.TimeZone != "" {
		jsOpts.Set("timeZone", opts.TimeZone)
	}
	if opts.HourCycle != "" {
		jsOpts.Set("hourCycle", opts.HourCycle)
	}
	df := intlObj.Get("DateTimeFormat").New(localeArg(locale), jsOpts)
	jsDate := js.Global().Get("Date").New(float64(t.UnixMilli()))
	return df.Call("format", jsDate).String()
}

// FormatRelativeTime formats value and unit using the browser's Intl.RelativeTimeFormat.
func FormatRelativeTime(locale string, value float64, unit RelativeTimeUnit) string {
	intlObj := js.Global().Get("Intl")
	if intlObj.IsUndefined() || intlObj.IsNull() {
		return strconv.FormatFloat(value, 'f', -1, 64) + " " + string(unit)
	}
	if unit == "" {
		unit = UnitSecond
	}
	rtf := intlObj.Get("RelativeTimeFormat").New(localeArg(locale))
	return rtf.Call("format", value, string(unit)).String()
}

// PluralRule returns the CLDR plural category for n using Intl.PluralRules.
func PluralRule(locale string, n float64) PluralCategory {
	intlObj := js.Global().Get("Intl")
	if intlObj.IsUndefined() || intlObj.IsNull() {
		if n == 1 {
			return PluralOne
		}
		return PluralOther
	}
	pr := intlObj.Get("PluralRules").New(localeArg(locale))
	return PluralCategory(pr.Call("select", n).String())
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

func localeArg(locale string) any {
	if locale == "" {
		return js.Undefined()
	}
	return locale
}
