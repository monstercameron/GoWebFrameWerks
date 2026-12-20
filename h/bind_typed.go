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
// <input> elements backed by any rx.Writable[int] (such as *rx.Signal,
// *rx.FieldSignal, *rx.KeyedFieldSignal, or *storage.StoredSignal).
//
// Values are formatted with strconv.Itoa and parsed with
// strconv.Atoi(strings.TrimSpace(s)). Empty input clears the value to zero and
// keeps the box empty (it is not rewritten to "0" while the user types);
// incomplete or other non-numeric input is ignored without clobbering the
// writable. Returns nil if w is nil or a
// typed-nil writable.
func BindIntValue(w rx.Writable[int]) Item {
	if w == nil || nilWritable(w, func() { w.Peek() }) {
		return nil
	}
	var cleared bool
	return view.BindValueItem{
		Read: func(tok view.TrackToken) string {
			v := w.Get(toTrack(tok))
			if cleared && v == 0 {
				return ""
			}
			cleared = false
			return strconv.Itoa(v)
		},
		Write: func(s string) {
			if strings.TrimSpace(s) == "" {
				cleared = true
				w.Set(0)
				return
			}
			if v, ok := parseIntInput(s); ok {
				cleared = false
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
// strconv.Atoi(strings.TrimSpace(s)). Empty input calls set with zero;
// incomplete or other non-numeric user input is ignored. Returns nil if both
// get and set are nil.
func BindIntValueFn(get rx.Getter[int], set func(int)) Item {
	if get == nil && set == nil {
		return nil
	}
	var read func(view.TrackToken) string
	var peek func() string
	var write func(string)
	var cleared bool
	if get != nil {
		peek = func() string { return strconv.Itoa(get(rx.Untracked())) }
		read = func(tok view.TrackToken) string {
			v := get(toTrack(tok))
			if cleared && v == 0 {
				return ""
			}
			cleared = false
			return strconv.Itoa(v)
		}
	}
	if set != nil {
		write = func(s string) {
			if strings.TrimSpace(s) == "" {
				cleared = true
				set(0)
				return
			}
			if v, ok := parseIntInput(s); ok {
				cleared = false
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

// BindFloatValue creates an IME-safe two-way controlled floating-point
// binding for <input> elements backed by any rx.Writable[float64].
//
// Values are formatted with strconv.FormatFloat(v, 'f', -1, 64) and parsed
// with strconv.ParseFloat(strings.TrimSpace(s), 64), rejecting NaN, ±Inf, and
// incomplete/non-numeric user input without clobbering the writable. Empty
// input clears the value to zero.
//
// While the text the user typed still parses to the bound value, the input
// keeps that text: "1.0" stays "1.0" instead of becoming "1" under the caret.
// A value changed from outside to a different number replaces the text with
// the canonical form. Returns nil if w is nil or a typed-nil writable.
func BindFloatValue(w rx.Writable[float64]) Item {
	if w == nil || nilWritable(w, func() { w.Peek() }) {
		return nil
	}
	return floatInputBinding(w.Get, w.Set, func() float64 { return w.Peek() })
}

// BindFloatValueFn creates an IME-safe two-way controlled floating-point
// binding for <input> elements from an explicit reactive float64 getter and
// setter callback.
//
// Values are formatted with strconv.FormatFloat(v, 'f', -1, 64) and parsed
// with strconv.ParseFloat(strings.TrimSpace(s), 64), rejecting NaN, ±Inf, and
// incomplete/non-numeric user input without calling set. Equivalent typed
// text is kept as described on BindFloatValue.
// Returns nil if both get and set are nil.
func BindFloatValueFn(get rx.Getter[float64], set func(float64)) Item {
	if get == nil && set == nil {
		return nil
	}
	return floatInputBinding(get, set, func() float64 { return get(rx.Untracked()) })
}

// floatInputBinding builds the BindValueItem shared by BindFloatValue and
// BindFloatValueFn. It remembers the last text Write accepted. Read returns
// that text while it still parses to the current value, so each keystroke
// leaves the input's text alone; an intermediate "1.0" would otherwise be
// reformatted to "1" and lose the caret. The memory is per binding and is only
// touched from the element's event and update path, never from SSR.
func floatInputBinding(get rx.Getter[float64], set func(float64), peekValue func() float64) Item {
	var typed string
	var cleared bool
	var read func(view.TrackToken) string
	var peek func() string
	if get != nil {
		read = func(tok view.TrackToken) string {
			v := get(toTrack(tok))
			if cleared && v == 0 {
				return ""
			}
			cleared = false
			if typed != "" {
				if p, ok := parseFloatInput(typed); ok && p == v {
					return typed
				}
				typed = ""
			}
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
		peek = func() string { return strconv.FormatFloat(peekValue(), 'f', -1, 64) }
	}
	var write func(string)
	if set != nil {
		write = func(s string) {
			if strings.TrimSpace(s) == "" {
				typed = ""
				cleared = true
				set(0)
				return
			}
			v, ok := parseFloatInput(s)
			if !ok {
				typed = ""
				return
			}
			typed = s
			cleared = false
			set(v)
		}
	}
	return view.BindValueItem{
		Read:  read,
		Write: write,
		Peek:  peek,
	}
}
