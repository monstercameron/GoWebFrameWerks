package css

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// MediaWidthAtLeast returns an inclusive minimum-width media feature.
func MediaWidthAtLeast(v Length) string { return mediaLength("min-width", v) }

// MediaWidthGreaterThan returns an exclusive minimum-width media feature.
func MediaWidthGreaterThan(v Length) string { return mediaRange("width", ">", v) }

// MediaWidthAtMost returns an inclusive maximum-width media feature.
func MediaWidthAtMost(v Length) string { return mediaLength("max-width", v) }

// MediaWidthLessThan returns an exclusive maximum-width media feature.
func MediaWidthLessThan(v Length) string { return mediaRange("width", "<", v) }

// MediaHeightAtLeast returns an inclusive minimum-height media feature.
func MediaHeightAtLeast(v Length) string { return mediaLength("min-height", v) }

// MediaHeightGreaterThan returns an exclusive minimum-height media feature.
func MediaHeightGreaterThan(v Length) string { return mediaRange("height", ">", v) }

// MediaHeightAtMost returns an inclusive maximum-height media feature.
func MediaHeightAtMost(v Length) string { return mediaLength("max-height", v) }

// MediaHeightLessThan returns an exclusive maximum-height media feature.
func MediaHeightLessThan(v Length) string { return mediaRange("height", "<", v) }

// MediaAnd combines validated media conditions with CSS's and operator.
func MediaAnd(conditions ...string) string {
	if len(conditions) == 0 {
		panic(errcode.New(errcode.SecRawCSSEscape, "media query must not be empty", nil))
	}
	for _, condition := range conditions {
		if err := validateSelectorOrQuery(condition); err != nil {
			panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
		}
	}
	return strings.Join(conditions, " and ")
}

func mediaLength(feature string, v Length) string {
	s := string(v)
	if !validMediaLength(s) {
		panic(errcode.New(errcode.SecRawCSSEscape, "media length must be a non-negative px, rem, em, vw, or vh value", nil))
	}
	return "(" + feature + ": " + s + ")"
}

func mediaRange(feature, op string, v Length) string {
	s := string(v)
	if !validMediaLength(s) {
		panic(errcode.New(errcode.SecRawCSSEscape, "media length must be a non-negative px, rem, em, vw, or vh value", nil))
	}
	return "(" + feature + " " + op + " " + s + ")"
}

func validMediaLength(s string) bool {
	if len(s) < 3 {
		return false
	}
	i := 0
	digit := false
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		digit = true
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			digit = true
			i++
		}
	}
	if !digit {
		return false
	}
	unit := s[i:]
	return unit == "px" || unit == "rem" || unit == "em" || unit == "vw" || unit == "vh"
}
