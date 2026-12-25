package router

import (
	"slices"
	"strings"
)

const upperHex = "0123456789ABCDEF"

func parseRawURL(raw string) (path, rawQuery, hash string) {
	s := raw
	if i := strings.IndexByte(s, '#'); i >= 0 {
		hash = s[i+1:]
		s = s[:i]
	}
	if i := strings.IndexByte(s, '?'); i >= 0 {
		rawQuery = s[i+1:]
		s = s[:i]
	}
	path = normalizePath(s)
	return path, rawQuery, hash
}

func formatURL(path, rawQuery, hash string) string {
	var b strings.Builder
	b.Grow(len(path) + len(rawQuery) + len(hash) + 2)
	b.WriteString(normalizePath(path))
	if rawQuery != "" {
		b.WriteByte('?')
		b.WriteString(rawQuery)
	}
	if hash != "" {
		b.WriteByte('#')
		b.WriteString(hash)
	}
	return b.String()
}

func parseQuery(rawQuery string) map[string][]string {
	if rawQuery == "" {
		return nil
	}
	out := make(map[string][]string)
	for len(rawQuery) > 0 {
		part := rawQuery
		if i := strings.IndexByte(rawQuery, '&'); i >= 0 {
			part = rawQuery[:i]
			rawQuery = rawQuery[i+1:]
		} else {
			rawQuery = ""
		}
		if part == "" {
			continue
		}
		key, val := part, ""
		if eq := strings.IndexByte(part, '='); eq >= 0 {
			key = part[:eq]
			val = part[eq+1:]
		}
		k := queryUnescape(key)
		v := queryUnescape(val)
		out[k] = append(out[k], v)
	}
	return out
}

// nextQueryValue returns the first value of parameter key in rawQuery and what
// follows it. It allocates only to decode an escaped name or value.
func nextQueryValue(rawQuery, key string) (val, rest string, ok bool) {
	for rawQuery != "" {
		var part string
		part, rawQuery, _ = strings.Cut(rawQuery, "&")
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		if queryUnescape(k) == key {
			return queryUnescape(v), rawQuery, true
		}
	}
	return "", "", false
}

// firstQueryValue returns the first value of parameter key in rawQuery, or "".
func firstQueryValue(rawQuery, key string) string {
	v, _, _ := nextQueryValue(rawQuery, key)
	return v
}

// queryValues returns all values of parameter key in rawQuery, or nil.
func queryValues(rawQuery, key string) []string {
	var out []string
	for {
		v, rest, ok := nextQueryValue(rawQuery, key)
		if !ok {
			return out
		}
		out = append(out, v)
		rawQuery = rest
	}
}

func setQueryParams(rawQuery string, updates map[string]string) string {
	type kv struct {
		k string
		v string
	}
	var pairs []kv
	replaced := make(map[string]bool, len(updates))

	rem := rawQuery
	for len(rem) > 0 {
		part := rem
		if i := strings.IndexByte(rem, '&'); i >= 0 {
			part = rem[:i]
			rem = rem[i+1:]
		} else {
			rem = ""
		}
		if part == "" {
			continue
		}
		pk, pv := part, ""
		if eq := strings.IndexByte(part, '='); eq >= 0 {
			pk = part[:eq]
			pv = part[eq+1:]
		}
		dk := queryUnescape(pk)
		if val, ok := updates[dk]; ok && dk != "" {
			if !replaced[dk] && val != "" {
				pairs = append(pairs, kv{k: dk, v: val})
				replaced[dk] = true
			}
			continue
		}
		pairs = append(pairs, kv{k: dk, v: queryUnescape(pv)})
	}

	var added []string
	for k, v := range updates {
		if k != "" && v != "" && !replaced[k] {
			added = append(added, k)
		}
	}
	slices.Sort(added)
	for _, k := range added {
		pairs = append(pairs, kv{k: k, v: updates[k]})
	}
	if len(pairs) == 0 {
		return ""
	}
	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(queryEscape(p.k))
		b.WriteByte('=')
		b.WriteString(queryEscape(p.v))
	}
	return b.String()
}

func setQueryParam(rawQuery, key, val string) string {
	type kv struct {
		k string
		v string
	}
	var pairs []kv
	replaced := false

	rem := rawQuery
	for len(rem) > 0 {
		part := rem
		if i := strings.IndexByte(rem, '&'); i >= 0 {
			part = rem[:i]
			rem = rem[i+1:]
		} else {
			rem = ""
		}
		if part == "" {
			continue
		}
		pk, pv := part, ""
		if eq := strings.IndexByte(part, '='); eq >= 0 {
			pk = part[:eq]
			pv = part[eq+1:]
		}
		dk := queryUnescape(pk)
		if dk == key {
			if !replaced && val != "" {
				pairs = append(pairs, kv{k: key, v: val})
				replaced = true
			}
			continue
		}
		pairs = append(pairs, kv{k: dk, v: queryUnescape(pv)})
	}

	if !replaced && val != "" {
		pairs = append(pairs, kv{k: key, v: val})
	}
	if len(pairs) == 0 {
		return ""
	}
	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(queryEscape(p.k))
		b.WriteByte('=')
		b.WriteString(queryEscape(p.v))
	}
	return b.String()
}

func queryUnescape(s string) string {
	need := false
	for i := 0; i < len(s); i++ {
		if s[i] == '+' || s[i] == '%' {
			need = true
			break
		}
	}
	if !need {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '+':
			b.WriteByte(' ')
		case '%':
			if i+2 < len(s) {
				hi := unhex(s[i+1])
				lo := unhex(s[i+2])
				if hi >= 0 && lo >= 0 {
					b.WriteByte(byte(hi<<4 | lo))
					i += 2
					continue
				}
			}
			b.WriteByte('%')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// unescapePathSegment percent-decodes one raw path segment for matching literals
// and binding params. Segment boundaries are fixed on the raw path before this
// runs, so an encoded slash ("%2F") stays inside its segment. A malformed escape
// ("%ZZ", "%4") is left as written, as queryUnescape does. It returns s without
// allocating when s holds no '%'.
func unescapePathSegment(s string) string {
	if strings.IndexByte(s, '%') < 0 {
		return s
	}
	buf := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi := unhex(s[i+1])
			lo := unhex(s[i+2])
			if hi >= 0 && lo >= 0 {
				buf = append(buf, byte(hi<<4|lo))
				i += 2
				continue
			}
		}
		buf = append(buf, s[i])
	}
	return string(buf)
}

func queryEscape(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isUnreserved(c) {
			b.WriteByte(c)
		} else if c == ' ' {
			b.WriteByte('+')
		} else {
			b.WriteByte('%')
			b.WriteByte(upperHex[c>>4])
			b.WriteByte(upperHex[c&0x0F])
		}
	}
	return b.String()
}

func isUnreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '_' || c == '.' || c == '~'
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c - 'a' + 10)
	case c >= 'A' && c <= 'F':
		return int(c - 'A' + 10)
	default:
		return -1
	}
}

func isExternalHref(href string) bool {
	for len(href) > 0 && href[0] <= 0x20 {
		href = href[1:]
	}
	if href == "" {
		return false
	}
	if strings.HasPrefix(href, "//") || strings.HasPrefix(href, "/\\") || strings.HasPrefix(href, "\\") {
		return true
	}
	if href[0] == '/' || href[0] == '#' || href[0] == '?' {
		return false
	}
	for i := 0; i < len(href); i++ {
		c := href[i]
		if c == ':' {
			return true
		}
		if c == '/' || c == '?' || c == '#' {
			return false
		}
	}
	return false
}
