package app

import (
	"strings"
	"unicode/utf8"
)

// matchOpenTag verifies html[pos:endPos] begins with <tag ...> (case-insensitive),
// returns the attribute span and index immediately after '>', or ok=false on mismatch.
func matchOpenTag(html string, pos, endPos int, wantTag string) (attrStart, attrEnd, after int, ok bool) {
	if pos >= endPos || html[pos] != '<' {
		return 0, 0, 0, false
	}
	i := pos + 1
	tlen := len(wantTag)
	if i+tlen > endPos {
		return 0, 0, 0, false
	}
	gotTag := html[i : i+tlen]
	if gotTag != wantTag && !hydrateEqualFoldASCII(gotTag, wantTag) {
		return 0, 0, 0, false
	}
	i += tlen
	if i >= endPos {
		return 0, 0, 0, false
	}
	c := html[i]
	if c == '>' {
		return i, i, i + 1, true
	}
	if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '/' {
		return 0, 0, 0, false
	}
	aStart := i
	var quote byte
	for i < endPos {
		ch := html[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			i++
			continue
		}
		if ch == '>' {
			return aStart, i, i + 1, true
		}
		i++
	}
	return 0, 0, 0, false
}

// findAttrValue returns the value of an attribute matching wantName in attrSpan
// (outside quoted values), with zero allocations.
func findAttrValue(attrSpan, wantName string) (string, bool) {
	n := len(attrSpan)
	i := 0
	for i < n {
		for i < n && (attrSpan[i] == ' ' || attrSpan[i] == '\t' || attrSpan[i] == '\n' || attrSpan[i] == '\r' || attrSpan[i] == '/') {
			i++
		}
		if i >= n {
			break
		}
		nameStart := i
		for i < n && attrSpan[i] != '=' && attrSpan[i] != ' ' && attrSpan[i] != '\t' && attrSpan[i] != '\n' && attrSpan[i] != '\r' {
			i++
		}
		name := attrSpan[nameStart:i]
		for i < n && (attrSpan[i] == ' ' || attrSpan[i] == '\t' || attrSpan[i] == '\n' || attrSpan[i] == '\r') {
			i++
		}
		if i < n && attrSpan[i] == '=' {
			i++
			for i < n && (attrSpan[i] == ' ' || attrSpan[i] == '\t' || attrSpan[i] == '\n' || attrSpan[i] == '\r') {
				i++
			}
			if i >= n {
				break
			}
			var val string
			if attrSpan[i] == '"' || attrSpan[i] == '\'' {
				q := attrSpan[i]
				i++
				vStart := i
				for i < n && attrSpan[i] != q {
					i++
				}
				val = attrSpan[vStart:i]
				if i < n {
					i++
				}
			} else {
				vStart := i
				for i < n && attrSpan[i] != ' ' && attrSpan[i] != '\t' && attrSpan[i] != '\n' && attrSpan[i] != '\r' {
					i++
				}
				val = attrSpan[vStart:i]
			}
			if name == wantName {
				return val, true
			}
		}
	}
	return "", false
}

// attrSpanHasDataFWPrefix checks whether an HTML open tag's attribute span contains
// data-fw="<rowPrefix><idx>" outside quoted attribute values with zero allocations.
func attrSpanHasDataFWPrefix(attrSpan, rowPrefix string, idx int32) bool {
	val, ok := findAttrValue(attrSpan, "data-fw")
	return ok && equalsScopePrefix(val, rowPrefix, idx)
}

// attrSpanHasDataFWParts checks whether an HTML open tag's attribute span contains
// data-fw="<forScope>:K:<keyEsc>.<idx>" outside quoted attribute values with zero allocations.
func attrSpanHasDataFWParts(attrSpan, forScope, keyEsc string, idx int32) bool {
	val, ok := findAttrValue(attrSpan, "data-fw")
	return ok && equalsScopeParts(val, forScope, keyEsc, idx)
}

// matchCloseTag verifies html[pos:endPos] begins with </tag> and returns the index after '>'.
func matchCloseTag(html string, pos, endPos int, wantTag string) (int, bool) {
	if pos+2 >= endPos || html[pos] != '<' || html[pos+1] != '/' {
		return 0, false
	}
	i := pos + 2
	tlen := len(wantTag)
	if i+tlen >= endPos {
		return 0, false
	}
	gotTag := html[i : i+tlen]
	if gotTag != wantTag && !hydrateEqualFoldASCII(gotTag, wantTag) {
		return 0, false
	}
	i += tlen
	if html[i] == '>' {
		return i + 1, true
	}
	for i < endPos && (html[i] == ' ' || html[i] == '\t' || html[i] == '\n' || html[i] == '\r') {
		i++
	}
	if i >= endPos || html[i] != '>' {
		return 0, false
	}
	return i + 1, true
}

// skipToClosingTag advances past the interior of a static element until its
// matching closing </targetTag>, properly handling nested same-name tags, void
// tags, comments, and quoted attributes.
func skipToClosingTag(html string, pos, endPos int, targetTag string) int {
	depth := 1
	for pos < endPos {
		rel := strings.IndexByte(html[pos:endPos], '<')
		if rel < 0 {
			return -1
		}
		pos += rel
		if pos+4 <= endPos && html[pos+1] == '!' && html[pos+2] == '-' && html[pos+3] == '-' {
			endC := strings.Index(html[pos+4:endPos], "-->")
			if endC < 0 {
				return -1
			}
			pos = pos + 4 + endC + 3
			continue
		}
		if pos+1 < endPos && html[pos+1] == '/' {
			i := pos + 2
			tStart := i
			for i < endPos && html[i] != '>' && html[i] != ' ' && html[i] != '\t' && html[i] != '\n' && html[i] != '\r' {
				i++
			}
			closeTag := html[tStart:i]
			gt := strings.IndexByte(html[i:endPos], '>')
			if gt < 0 {
				return -1
			}
			pos = i + gt + 1
			if closeTag == targetTag || hydrateEqualFoldASCII(closeTag, targetTag) {
				depth--
				if depth == 0 {
					return pos
				}
			}
			continue
		}
		// Opening tag
		i := pos + 1
		tStart := i
		for i < endPos && html[i] != '>' && html[i] != ' ' && html[i] != '\t' && html[i] != '\n' && html[i] != '\r' && html[i] != '/' {
			i++
		}
		openTag := html[tStart:i]
		var quote byte
		for i < endPos {
			ch := html[i]
			if quote != 0 {
				if ch == quote {
					quote = 0
				}
				i++
				continue
			}
			if ch == '"' || ch == '\'' {
				quote = ch
				i++
				continue
			}
			if ch == '>' {
				i++
				break
			}
			i++
		}
		pos = i
		if (openTag == targetTag || hydrateEqualFoldASCII(openTag, targetTag)) && !isVoidHTMLTag(openTag) {
			depth++
		}
	}
	return -1
}

// unescapeInnerHTMLText decodes HTML entities emitted by Element.innerHTML text
// serialization, using a zero-allocation fast path when no '&' is present.
func unescapeInnerHTMLText(s string) string {
	firstAmp := strings.IndexByte(s, '&')
	if firstAmp < 0 {
		return s
	}
	return unescapeInnerHTMLTextSlow(s, firstAmp)
}

//go:noinline
func unescapeInnerHTMLTextSlow(s string, firstAmp int) string {
	buf := make([]byte, 0, len(s))
	buf = append(buf, s[:firstAmp]...)
	i := firstAmp
	for i < len(s) {
		if s[i] != '&' {
			next := strings.IndexByte(s[i:], '&')
			if next < 0 {
				buf = append(buf, s[i:]...)
				break
			}
			buf = append(buf, s[i:i+next]...)
			i += next
			continue
		}
		semi := strings.IndexByte(s[i:], ';')
		if semi > 1 && semi <= 10 {
			ent := s[i+1 : i+semi]
			var repl byte
			switch ent {
			case "amp":
				repl = '&'
			case "lt":
				repl = '<'
			case "gt":
				repl = '>'
			case "quot":
				repl = '"'
			case "apos", "#39", "#x27", "#X27":
				repl = '\''
			case "nbsp":
				buf = append(buf, "\u00a0"...)
				i += semi + 1
				continue
			}
			if repl != 0 {
				buf = append(buf, repl)
				i += semi + 1
				continue
			}
			if len(ent) > 1 && ent[0] == '#' {
				base := uint32(10)
				numStr := ent[1:]
				if len(ent) > 2 && (ent[1] == 'x' || ent[1] == 'X') {
					base = 16
					numStr = ent[2:]
				}
				if code, ok := parseEntityCodePoint(numStr, base); ok && code > 0 && code <= 0x10FFFF {
					buf = utf8.AppendRune(buf, rune(code))
					i += semi + 1
					continue
				}
			}
		}
		buf = append(buf, '&')
		i++
	}
	return string(buf)
}

// parseEntityCodePoint parses the digits of a numeric character reference in
// base 10 or 16. It rejects empty input, signs, underscores and any value above
// 0x10FFFF, matching strconv.ParseUint(s, base, 32) for every value the caller
// accepts. Avoiding strconv.ParseUint keeps *strconv.NumError and its quoting
// machinery out of minimal Wasm bundles.
func parseEntityCodePoint(s string, base uint32) (uint32, bool) {
	if s == "" {
		return 0, false
	}
	var n uint32
	for i := 0; i < len(s); i++ {
		c := s[i]
		var d uint32
		switch {
		case c >= '0' && c <= '9':
			d = uint32(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint32(c-'A') + 10
		default:
			return 0, false
		}
		if d >= base {
			return 0, false
		}
		n = n*base + d
		if n > 0x10FFFF {
			return 0, false
		}
	}
	return n, true
}

func isUnescapedQueryByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
		c == '-' || c == '_' || c == '.' || c == '~'
}

// escapeQueryKey matches net/url.QueryEscape encoding for hydration key lookup
// without importing net/url. Uses a zero-allocation fast path for safe ASCII keys.
func escapeQueryKey(s string) string {
	for i := 0; i < len(s); i++ {
		if !isUnescapedQueryByte(s[i]) {
			return escapeQueryKeySlow(s, i)
		}
	}
	return s
}

//go:noinline
func escapeQueryKeySlow(s string, first int) string {
	const hex = "0123456789ABCDEF"
	buf := make([]byte, 0, len(s)+8)
	buf = append(buf, s[:first]...)
	for i := first; i < len(s); i++ {
		c := s[i]
		if isUnescapedQueryByte(c) {
			buf = append(buf, c)
		} else if c == ' ' {
			buf = append(buf, '+')
		} else {
			buf = append(buf, '%', hex[c>>4], hex[c&0x0f])
		}
	}
	return string(buf)
}
