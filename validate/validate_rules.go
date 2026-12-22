package validate

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// Required rejects empty or whitespace-only strings.
func Required(msg string) FieldRule[string] {
	return func(v string) string {
		if strings.TrimSpace(v) == "" {
			return msg
		}
		return ""
	}
}

// MinLen rejects strings with fewer than n Unicode runes.
func MinLen(n int, msg string) FieldRule[string] {
	return func(v string) string {
		if utf8.RuneCountInString(v) < n {
			return msg
		}
		return ""
	}
}

// MaxLen rejects strings with more than n Unicode runes.
func MaxLen(n int, msg string) FieldRule[string] {
	return func(v string) string {
		if utf8.RuneCountInString(v) > n {
			return msg
		}
		return ""
	}
}

// Email validates non-empty email addresses without regular expressions.
// Pair with Required to disallow empty strings.
func Email(msg string) FieldRule[string] {
	return func(v string) string {
		if v == "" {
			return ""
		}
		if !isValidEmail(v) {
			return msg
		}
		return ""
	}
}

// URL validates non-empty http:// or https:// URLs with a non-empty host
// without importing net/url or regexp. Pair with Required to disallow empty
// strings.
func URL(msg string) FieldRule[string] {
	return func(v string) string {
		if v == "" {
			return ""
		}
		if !isValidHTTPURL(v) {
			return msg
		}
		return ""
	}
}

func isValidHTTPURL(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] == 0x7f {
			return false
		}
	}
	var rest string
	if len(s) >= 7 && strings.EqualFold(s[:7], "http://") {
		rest = s[7:]
	} else if len(s) >= 8 && strings.EqualFold(s[:8], "https://") {
		rest = s[8:]
	} else {
		return false
	}
	authEnd := strings.IndexAny(rest, "/?#")
	authority := rest
	if authEnd >= 0 {
		authority = rest[:authEnd]
	}
	if authority == "" {
		return false
	}
	hostport := authority
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		if at == 0 {
			return false
		}
		hostport = authority[at+1:]
	}
	if hostport == "" {
		return false
	}
	if hostport[0] == '[' {
		closeIdx := strings.IndexByte(hostport, ']')
		if closeIdx <= 1 {
			return false
		}
		ipv6 := hostport[1:closeIdx]
		for i := 0; i < len(ipv6); i++ {
			c := ipv6[i]
			ok := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == ':' || c == '.'
			if !ok {
				return false
			}
		}
		tail := hostport[closeIdx+1:]
		if tail == "" {
			return true
		}
		if tail[0] != ':' {
			return false
		}
		return isValidPort(tail[1:])
	}

	host := hostport
	if colon := strings.IndexByte(hostport, ':'); colon >= 0 {
		if strings.IndexByte(hostport[colon+1:], ':') >= 0 {
			return false
		}
		host = hostport[:colon]
		if !isValidPort(hostport[colon+1:]) {
			return false
		}
	}
	return isValidHost(host)
}

func isValidPort(p string) bool {
	if len(p) == 0 || len(p) > 5 {
		return false
	}
	n := 0
	for i := 0; i < len(p); i++ {
		if p[i] < '0' || p[i] > '9' {
			return false
		}
		n = n*10 + int(p[i]-'0')
	}
	return n >= 1 && n <= 65535
}

// OneOf validates that a string value is equal to one of the allowed values.
func OneOf(allowed []string, msg string) FieldRule[string] {
	cp := make([]string, len(allowed))
	copy(cp, allowed)
	return func(v string) string {
		if slices.Contains(cp, v) {
			return ""
		}
		return msg
	}
}

// EqualsField returns a cross-field Rule[T] verifying that field has the same
// value as otherField (for example, password confirmation). It works in both
// Schema.Validate(v) and reactive Form.Validate().
func EqualsField[T any](field, otherField, msg string) Rule[T] {
	return Rule[T]{
		name: field,
		validateCross: func(val string, lookup func(string) string) string {
			if lookup == nil {
				return ""
			}
			if val != lookup(otherField) {
				return msg
			}
			return ""
		},
	}
}

// Range validates that a numeric value is within [min, max] inclusive.
func Range[N Ordered](min, max N, msg string) FieldRule[N] {
	return func(v N) string {
		if !(v >= min && v <= max) {
			return msg
		}
		return ""
	}
}

// Custom wraps an arbitrary validation predicate as a FieldRule.
func Custom[F any](fn func(F) string) FieldRule[F] {
	return fn
}
