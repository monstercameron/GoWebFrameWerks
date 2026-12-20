package validate

import (
	"strings"
	"unicode"
)

// isValidEmail follows the HTML Living Standard's valid e-mail address
// production, checked byte by byte (no regexp): a non-empty local part of
// ASCII letters, digits and the characters .!#$%&'*+/=?^_`{|}~- and a domain
// of one or more dot-separated labels of ASCII letters, digits and interior
// hyphens. The length caps of RFC 5321 stay in place.
func isValidEmail(s string) bool {
	if len(s) > 254 {
		return false
	}
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at > 64 {
		return false
	}
	for i := 0; i < at; i++ {
		if !isEmailLocalByte(s[i]) {
			return false
		}
	}
	return isEmailDomain(s[at+1:])
}

func isEmailLocalByte(c byte) bool {
	if isLDHAlnum(c) {
		return true
	}
	return strings.IndexByte(".!#$%&'*+/=?^_`{|}~-", c) >= 0
}

// isEmailDomain checks labels of the HTML e-mail production: each label starts
// and ends with an ASCII letter or digit and may contain hyphens between them,
// at most 63 bytes long. A single label such as "localhost" is valid.
func isEmailDomain(d string) bool {
	if d == "" {
		return false
	}
	for start := 0; ; {
		end := strings.IndexByte(d[start:], '.')
		label := d[start:]
		if end >= 0 {
			label = d[start : start+end]
		}
		if !isEmailLabel(label) {
			return false
		}
		if end < 0 {
			return true
		}
		start += end + 1
	}
}

func isEmailLabel(l string) bool {
	if l == "" || len(l) > 63 {
		return false
	}
	if !isLDHAlnum(l[0]) || !isLDHAlnum(l[len(l)-1]) {
		return false
	}
	for i := 1; i < len(l)-1; i++ {
		if !isLDHAlnum(l[i]) && l[i] != '-' {
			return false
		}
	}
	return true
}

func isLDHAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// isValidHost follows the WHATWG URL host parser for domains: ASCII letters,
// digits, hyphens and underscores, plus Unicode letters, digits and marks for
// internationalised names (the same names are accepted in punycode form). A
// final label that looks numeric is parsed as an IPv4 address, so out-of-range
// or malformed addresses fail the way they do in a browser.
func isValidHost(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	if host[0] == '.' || host[len(host)-1] == '.' || strings.Contains(host, "..") {
		return false
	}
	for _, r := range host {
		if r == '.' || r == '-' || r == '_' || (r < unicodeASCIILimit && isLDHAlnum(byte(r))) {
			continue
		}
		if r < unicodeASCIILimit || !(unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)) {
			return false
		}
	}
	for start := 0; start <= len(host); {
		end := strings.IndexByte(host[start:], '.')
		label := host[start:]
		if end >= 0 {
			label = host[start : start+end]
		}
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		if end < 0 {
			break
		}
		start += end + 1
	}
	last := host[strings.LastIndexByte(host, '.')+1:]
	if endsInNumber(last) {
		return isValidIPv4(host)
	}
	return true
}

const unicodeASCIILimit = 0x80

// endsInNumber reports whether a host's final label is decimal digits or a
// 0x-prefixed hexadecimal number, the WHATWG cue for an IPv4 address.
func endsInNumber(l string) bool {
	if len(l) >= 2 && l[0] == '0' && (l[1] == 'x' || l[1] == 'X') {
		for i := 2; i < len(l); i++ {
			if !isHexByte(l[i]) {
				return false
			}
		}
		return true
	}
	if l == "" {
		return false
	}
	for i := 0; i < len(l); i++ {
		if l[i] < '0' || l[i] > '9' {
			return false
		}
	}
	return true
}

func isHexByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// isValidIPv4 implements the WHATWG IPv4 parser for 1 to 4 dot-separated parts:
// every part but the last is at most 255, and the last fills the remaining
// bytes. Parts may be decimal, 0-prefixed octal or 0x-prefixed hexadecimal.
func isValidIPv4(host string) bool {
	const maxValue = 1 << 32
	var vals [4]uint64
	n := 0
	for rest := host; ; {
		end := strings.IndexByte(rest, '.')
		part := rest
		if end >= 0 {
			part = rest[:end]
		}
		if n == len(vals) {
			return false
		}
		v, ok := parseIPv4Part(part, maxValue)
		if !ok {
			return false
		}
		vals[n] = v
		n++
		if end < 0 {
			break
		}
		rest = rest[end+1:]
	}
	for i := 0; i < n-1; i++ {
		if vals[i] > 255 {
			return false
		}
	}
	limit := uint64(1) << (8 * uint(5-n))
	return vals[n-1] < limit
}

func parseIPv4Part(p string, maxValue uint64) (uint64, bool) {
	base := uint64(10)
	digits := p
	switch {
	case len(p) >= 2 && p[0] == '0' && (p[1] == 'x' || p[1] == 'X'):
		base, digits = 16, p[2:]
	case len(p) >= 2 && p[0] == '0':
		base, digits = 8, p[1:]
	case p == "":
		return 0, false
	}
	var v uint64
	for i := 0; i < len(digits); i++ {
		c := digits[i]
		var d uint64
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case base == 16 && c >= 'a' && c <= 'f':
			d = uint64(c-'a') + 10
		case base == 16 && c >= 'A' && c <= 'F':
			d = uint64(c-'A') + 10
		default:
			return 0, false
		}
		if d >= base {
			return 0, false
		}
		v = v*base + d
		if v > maxValue {
			return 0, false
		}
	}
	return v, true
}
