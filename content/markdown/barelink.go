package markdown

import "strings"

// bareLinkAt reads a URL without angle brackets at pos, by the rules of the GFM
// autolink extension: it starts with http://, https:// or www. at the start of
// the text or after a space, "*", "_", "~" or "(", and it runs to the next
// space or "<", without the punctuation that ends a sentence. end is 0 when
// there is no link at pos. The caller must then not look again before scanned,
// which keeps a long run of near misses linear.
func bareLinkAt(src string, pos int) (end, scanned int) {
	if pos > 0 && !strings.ContainsRune(" \t\n*_~(", rune(src[pos-1])) {
		return 0, 0
	}
	host, needsDot := pos, false
	switch {
	case hasPrefixFold(src[pos:], "http://"):
		host += len("http://")
	case hasPrefixFold(src[pos:], "https://"):
		host += len("https://")
	case hasPrefixFold(src[pos:], "www."):
		needsDot = true
	default:
		return 0, 0
	}
	hostEnd := host
	for hostEnd < len(src) && isHostByte(src[hostEnd]) {
		hostEnd++
	}
	end = hostEnd
	for end < len(src) && src[end] > ' ' && src[end] != '<' && src[end] != 0x7f {
		end++
	}
	if end-pos > maxLinkField || !validBareHost(src[host:hostEnd], needsDot) {
		return 0, end
	}
	end = trimBareEnd(src, host, end)
	if end <= host {
		return 0, end
	}
	return end, end
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func isHostByte(c byte) bool {
	return isASCIIAlnum(c) || c == '-' || c == '_' || c == '.' || c >= 0x80
}

// validBareHost checks a host name. Its last two labels may not hold an
// underscore. needsDot asks for a dot in it, as for "www.example"; with a scheme
// none is needed, so http://localhost is a link.
func validBareHost(host string, needsDot bool) bool {
	host = strings.TrimRight(host, ".-_")
	if host == "" || host[0] == '.' || strings.Contains(host, "..") {
		return false
	}
	last := strings.LastIndexByte(host, '.')
	if last < 0 {
		return !needsDot && !strings.Contains(host, "_")
	}
	return !strings.Contains(host[strings.LastIndexByte(host[:last], '.')+1:], "_")
}

// trimBareEnd drops what follows a URL in a sentence: closing punctuation, a
// ")" without its "(", and a trailing character reference such as "&amp;".
func trimBareEnd(src string, start, end int) int {
	closers := strings.Count(src[start:end], ")") - strings.Count(src[start:end], "(")
	for end > start {
		switch src[end-1] {
		case '?', '!', '.', ',', ':', '*', '_', '~', '\'', '"':
			end--
		case ')':
			if closers <= 0 {
				return end
			}
			closers--
			end--
		case ';':
			k := end - 2
			for k > start && isASCIIAlnum(src[k]) {
				k--
			}
			if src[k] == '&' && k < end-2 {
				end = k
			} else {
				end--
			}
		default:
			return end
		}
	}
	return end
}
