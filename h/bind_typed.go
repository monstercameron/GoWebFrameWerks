package h

import (
	"math"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func parseIntInput(s string) (int, bool) {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseFloatInput(s string) (float64, bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// BindIntValue creates an IME-safe two-way controlled numeric binding for
// <input> elements backed by a *rx.Signal[int].
//
// Values are formatted with strconv.Itoa and parsed with
// strconv.Atoi(strings.TrimSpace(s)). Incomplete or non-numeric user input
// (such as "" or "-") is safely ignored without panicking or clobbering the
// bound signal. Returns nil if sig is nil.
func BindIntValue(sig *rx.Signal[int]) Item {
	if sig == nil {
		return nil
	}
	return BindIntValueTo(sig)
}

// BindIntValueTo creates an IME-safe two-way controlled numeric binding for
// <input> elements backed by any rx.Writable[int] (such as *rx.Signal,
// *rx.FieldSignal, *rx.KeyedFieldSignal, or *storage.StoredSignal).
//
// Values are formatted with strconv.Itoa and parsed with
// strconv.Atoi(strings.TrimSpace(s)). Incomplete or non-numeric user input
// is ignored without clobbering the writable. Returns nil if w is nil or a
// typed-nil writable.
func BindIntValueTo(w rx.Writable[int]) Item {
	if isNilWritable(w) {
		return nil
	}
	return view.BindValueItem{
		Read: func(tok view.TrackToken) string { return strconv.Itoa(w.Get(toTrack(tok))) },
		Write: func(s string) {
			if v, ok := parseIntInput(s); ok {
				w.Set(v)
			}
		},
		Peek: func() string { return strconv.Itoa(w.Peek()) },
	}
}

// BindIntValueFn creates an IME-safe two-way controlled numeric binding for
// <input> elements from an explicit reactive int getter and setter callback.
//
// Values are formatted with strconv.Itoa and parsed with
// strconv.Atoi(strings.TrimSpace(s)). Incomplete or non-numeric user input
// is ignored without calling set. Returns nil if both get and set are nil.
func BindIntValueFn(get rx.Getter[int], set func(int)) Item {
	if get == nil && set == nil {
		return nil
	}
	var read func(view.TrackToken) string
	var peek func() string
	if get != nil {
		read = func(tok view.TrackToken) string { return strconv.Itoa(get(toTrack(tok))) }
		peek = func() string { return strconv.Itoa(get(rx.Untracked())) }
	}
	var write func(string)
	if set != nil {
		write = func(s string) {
			if v, ok := parseIntInput(s); ok {
				set(v)
			}
		}
	}
	return view.BindValueItem{
		Read:  read,
		Write: write,
		Peek:  peek,
	}
}

// BindFloatValue creates an IME-safe two-way controlled floating-point binding
// for <input> elements backed by a *rx.Signal[float64].
//
// Values are formatted with strconv.FormatFloat(v, 'f', -1, 64) and parsed
// with strconv.ParseFloat(strings.TrimSpace(s), 64), rejecting NaN, ±Inf, and
// incomplete/non-numeric user input without clobbering the bound signal.
// Returns nil if sig is nil.
func BindFloatValue(sig *rx.Signal[float64]) Item {
	if sig == nil {
		return nil
	}
	return BindFloatValueTo(sig)
}

// BindFloatValueTo creates an IME-safe two-way controlled floating-point
// binding for <input> elements backed by any rx.Writable[float64].
//
// Values are formatted with strconv.FormatFloat(v, 'f', -1, 64) and parsed
// with strconv.ParseFloat(strings.TrimSpace(s), 64), rejecting NaN, ±Inf, and
// incomplete/non-numeric user input without clobbering the writable.
// Returns nil if w is nil or a typed-nil writable.
func BindFloatValueTo(w rx.Writable[float64]) Item {
	if isNilWritable(w) {
		return nil
	}
	return view.BindValueItem{
		Read: func(tok view.TrackToken) string { return strconv.FormatFloat(w.Get(toTrack(tok)), 'f', -1, 64) },
		Write: func(s string) {
			if v, ok := parseFloatInput(s); ok {
				w.Set(v)
			}
		},
		Peek: func() string { return strconv.FormatFloat(w.Peek(), 'f', -1, 64) },
	}
}

// BindFloatValueFn creates an IME-safe two-way controlled floating-point
// binding for <input> elements from an explicit reactive float64 getter and
// setter callback.
//
// Values are formatted with strconv.FormatFloat(v, 'f', -1, 64) and parsed
// with strconv.ParseFloat(strings.TrimSpace(s), 64), rejecting NaN, ±Inf, and
// incomplete/non-numeric user input without calling set.
// Returns nil if both get and set are nil.
func BindFloatValueFn(get rx.Getter[float64], set func(float64)) Item {
	if get == nil && set == nil {
		return nil
	}
	var read func(view.TrackToken) string
	var peek func() string
	if get != nil {
		read = func(tok view.TrackToken) string { return strconv.FormatFloat(get(toTrack(tok)), 'f', -1, 64) }
		peek = func() string { return strconv.FormatFloat(get(rx.Untracked()), 'f', -1, 64) }
	}
	var write func(string)
	if set != nil {
		write = func(s string) {
			if v, ok := parseFloatInput(s); ok {
				set(v)
			}
		}
	}
	return view.BindValueItem{
		Read:  read,
		Write: write,
		Peek:  peek,
	}
}
