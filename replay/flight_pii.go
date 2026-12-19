package replay

import (
	"strings"
	"unicode/utf8"
)

func findEmailSpans(s string) []textSpan {
	if strings.IndexByte(s, '@') < 0 {
		return nil
	}
	var spans []textSpan
	last := 0
	searchFrom := 0
	for searchFrom < len(s) {
		relAt := strings.IndexByte(s[searchFrom:], '@')
		if relAt < 0 {
			break
		}
		at := searchFrom + relAt

		// Scan backwards for local part within [last, at), supporting Unicode,
		// apostrophes, and trailing '.'/'-' before '@'.
		localStart := at
		for localStart > last {
			r, sz := utf8.DecodeLastRuneInString(s[last:localStart])
			if !isEmailLocalRune(r) {
				break
			}
			localStart -= sz
		}
		for localStart < at {
			r, sz := utf8.DecodeRuneInString(s[localStart:at])
			if isEmailLocalStartRune(r) {
				break
			}
			localStart += sz
		}
		if localStart == at {
			searchFrom = at + 1
			continue
		}

		// Scan forwards for domain labels separated by '.'.
		domainEnd, ok := matchEmailDomain(s, at+1)
		if !ok {
			searchFrom = at + 1
			continue
		}

		spans = append(spans, textSpan{start: localStart, end: domainEnd})
		last = domainEnd
		searchFrom = domainEnd
	}
	return spans
}

func matchEmailDomain(s string, start int) (int, bool) {
	j := start
	labels := 0
	lastLabelStart := 0
	lastLabelEnd := 0

	for {
		if j >= len(s) {
			break
		}
		firstR, _ := utf8.DecodeRuneInString(s[j:])
		if !isEmailDomainStartRune(firstR) {
			break
		}
		lblStart := j
		for j < len(s) {
			r, sz := utf8.DecodeRuneInString(s[j:])
			if !isEmailDomainRune(r) {
				break
			}
			j += sz
		}
		lblEnd := j
		trimmedDash := false
		for lblEnd > lblStart && s[lblEnd-1] == '-' {
			lblEnd--
			trimmedDash = true
		}
		if lblEnd == lblStart {
			break
		}
		labels++
		lastLabelStart = lblStart
		lastLabelEnd = lblEnd

		if trimmedDash {
			// Stop before trailing '-' (e.g. "ada@example.com-").
			break
		}
		if j < len(s) && s[j] == '.' && j+1 < len(s) {
			nextR, _ := utf8.DecodeRuneInString(s[j+1:])
			if isEmailDomainStartRune(nextR) {
				j++
				continue
			}
		}
		break
	}

	if labels < 2 {
		return 0, false
	}
	tld := s[lastLabelStart:lastLabelEnd]
	if isValidEmailTLD(tld) {
		return lastLabelEnd, true
	}
	// Handle trailing "-suffix" glued to TLD (e.g. "ada@example.com-extra").
	if dash := strings.IndexByte(tld, '-'); dash >= 2 && !hasFoldPrefix(tld, "xn--") {
		prefix := tld[:dash]
		if isValidEmailTLD(prefix) {
			return lastLabelStart + dash, true
		}
	}
	return 0, false
}

func isValidEmailTLD(tld string) bool {
	if len(tld) < 2 {
		return false
	}
	if hasFoldPrefix(tld, "xn--") && len(tld) >= 6 {
		for i := 4; i < len(tld); i++ {
			if !isAlphaNum(tld[i]) && tld[i] != '-' {
				return false
			}
		}
		return tld[len(tld)-1] != '-'
	}
	runeCount := 0
	for i := 0; i < len(tld); {
		r, sz := utf8.DecodeRuneInString(tld[i:])
		if r < utf8.RuneSelf {
			if !isASCIIAlpha(byte(r)) {
				return false
			}
		} else if isUnicodeDelimiterRune(r) {
			return false
		}
		runeCount++
		i += sz
	}
	return runeCount >= 2
}

type digitGroup struct {
	start int
	end   int
}

func findCardNumberSpans(s string) []textSpan {
	var spans []textSpan
	for i := 0; i < len(s); {
		if !isDigit(s[i]) {
			i++
			continue
		}
		// Allow '_' as a left boundary (e.g. "cc_4111111111111111"), while
		// blocking alphanumerics like "v1234567890123456" or hex prefixes.
		if i > 0 && isAlphaNum(s[i-1]) {
			for i < len(s) && isDigit(s[i]) {
				i++
			}
			continue
		}

		var groups []digitGroup
		j := i
		for j < len(s) && isDigit(s[j]) {
			gStart := j
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			groups = append(groups, digitGroup{start: gStart, end: j})
			if j+1 < len(s) && (s[j] == ' ' || s[j] == '-' || s[j] == '.') && isDigit(s[j+1]) {
				j++
				continue
			}
			break
		}

		// Drop the final group if it runs directly into alphanumeric characters
		// (e.g. hex hash "0123456789abcdef" or "2027abc").
		if j < len(s) && isAlphaNum(s[j]) && len(groups) > 0 {
			groups = groups[:len(groups)-1]
		}
		if len(groups) == 0 {
			i = j
			continue
		}

		totalDigits := 0
		for _, g := range groups {
			totalDigits += g.end - g.start
		}

		if totalDigits >= 13 && totalDigits <= 19 {
			spans = append(spans, textSpan{
				start: groups[0].start,
				end:   groups[len(groups)-1].end,
			})
		} else if totalDigits > 19 && len(groups) > 1 {
			// Sliding 13-19 digit Luhn-valid window across separated digit groups
			// so adjacent numbers (e.g. "4111111111111111 2027") never mask a card.
			var digitsBuf [24]byte
			for gStart := 0; gStart < len(groups); {
				matchedEnd := -1
				digitCount := 0
				for gEnd := gStart; gEnd < len(groups); gEnd++ {
					gLen := groups[gEnd].end - groups[gEnd].start
					if digitCount+gLen > 19 {
						break
					}
					copy(digitsBuf[digitCount:], s[groups[gEnd].start:groups[gEnd].end])
					digitCount += gLen
					if digitCount >= 13 && luhnValid(digitsBuf[:digitCount]) {
						matchedEnd = gEnd
					}
				}
				if matchedEnd >= 0 {
					spans = append(spans, textSpan{
						start: groups[gStart].start,
						end:   groups[matchedEnd].end,
					})
					gStart = matchedEnd + 1
				} else {
					gStart++
				}
			}
		}

		i = j
	}
	return spans
}

func luhnValid(digits []byte) bool {
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	sum := 0
	alt := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if d < 0 || d > 9 {
			return false
		}
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return sum%10 == 0
}

func atWordBoundary(s string, i int) bool {
	return i == 0 || !isIdentChar(s[i-1])
}

func hasFoldPrefix(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isAlphaNum(c byte) bool {
	return isASCIIAlpha(c) || isDigit(c)
}

func isIdentChar(c byte) bool {
	return isAlphaNum(c) || c == '_'
}

func isBase64URLChar(c byte) bool {
	return isAlphaNum(c) || c == '-' || c == '_'
}

func isTokenBodyChar(c byte) bool {
	return isAlphaNum(c) || c == '_' || c == '-'
}

func isUnicodeDelimiterRune(r rune) bool {
	if r == utf8.RuneError || r == 0x00A0 || r == 0xFEFF {
		return true
	}
	if (r >= 0x2000 && r <= 0x206F) || (r >= 0x3000 && r <= 0x303F) {
		return true
	}
	if (r >= 0xFF00 && r <= 0xFF0F) || (r >= 0xFF1A && r <= 0xFF20) || (r >= 0xFF3B && r <= 0xFF40) || (r >= 0xFF5B && r <= 0xFF65) {
		return true
	}
	return false
}

func isEmailLocalRune(r rune) bool {
	if r < utf8.RuneSelf {
		c := byte(r)
		return isAlphaNum(c) || c == '.' || c == '_' || c == '%' || c == '+' || c == '-' || c == '\''
	}
	return !isUnicodeDelimiterRune(r)
}

func isEmailLocalStartRune(r rune) bool {
	if r < utf8.RuneSelf {
		c := byte(r)
		return isAlphaNum(c) || c == '_'
	}
	return !isUnicodeDelimiterRune(r)
}

func isEmailDomainStartRune(r rune) bool {
	if r < utf8.RuneSelf {
		return isAlphaNum(byte(r))
	}
	return !isUnicodeDelimiterRune(r)
}

func isEmailDomainRune(r rune) bool {
	if r < utf8.RuneSelf {
		c := byte(r)
		return isAlphaNum(c) || c == '-'
	}
	return !isUnicodeDelimiterRune(r)
}

func isBearerTokenChar(c byte) bool {
	if c <= 0x20 || c >= 0x7f {
		return false
	}
	switch c {
	case '"', '\'', ',', ';', ')', ']', '}', '<', '>', '&', '#':
		return false
	default:
		return true
	}
}
