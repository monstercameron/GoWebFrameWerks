package css

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func parseStyleRuleEntry(className string, e view.StyleRuleEntry) (atRules []string, suffix string, disabled bool, decls []declRule, ok bool) {
	s := strings.TrimSpace(e.CSS)
	for strings.HasPrefix(s, "@") {
		openIdx := indexByteOutsideQuotes(s, '{')
		if openIdx <= 0 {
			return nil, "", false, nil, false
		}
		closeIdx := findMatchingBrace(s, openIdx)
		if closeIdx < 0 || strings.TrimSpace(s[closeIdx+1:]) != "" {
			return nil, "", false, nil, false
		}
		atRule := strings.TrimSpace(s[:openIdx])
		if atRule == "" {
			return nil, "", false, nil, false
		}
		atRules = append(atRules, atRule)
		s = strings.TrimSpace(s[openIdx+1 : closeIdx])
	}

	openIdx := indexByteOutsideQuotes(s, '{')
	if openIdx < 0 {
		return nil, "", false, nil, false
	}
	closeIdx := findMatchingBrace(s, openIdx)
	if closeIdx <= openIdx+1 || strings.TrimSpace(s[closeIdx+1:]) != "" {
		return nil, "", false, nil, false
	}

	sel := strings.TrimSpace(s[:openIdx])
	body := s[openIdx+1 : closeIdx]
	if indexByteOutsideQuotes(body, '{') >= 0 || indexByteOutsideQuotes(body, '}') >= 0 {
		return nil, "", false, nil, false
	}

	decls = parseCSSDeclBody(body)
	if len(decls) == 0 {
		return nil, "", false, nil, false
	}

	suffix = extractSelectorSuffix(sel, className)
	disabled = e.Layer == LayerDisabled.String()
	if disabled && suffix == "" {
		suffix = ":disabled"
	}
	return atRules, suffix, disabled, decls, true
}

func extractSelectorSuffix(sel, className string) string {
	if sel == "" {
		return ""
	}
	if className != "" {
		prefix := "." + className
		if strings.HasPrefix(sel, prefix) {
			return sel[len(prefix):]
		}
	}
	if sel[0] == '.' {
		i := 1
		for i < len(sel) {
			b := sel[i]
			isIdent := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
			if !isIdent {
				break
			}
			i++
		}
		return sel[i:]
	}
	return ""
}

func parseCSSDeclBody(body string) []declRule {
	var out []declRule
	var inSingle, inDouble bool
	start := 0
	for i := 0; i <= len(body); i++ {
		if i < len(body) {
			switch body[i] {
			case '\'':
				if !inDouble {
					inSingle = !inSingle
				}
				continue
			case '"':
				if !inSingle {
					inDouble = !inDouble
				}
				continue
			case ';':
				if inSingle || inDouble {
					continue
				}
			default:
				continue
			}
		}
		p := strings.TrimSpace(body[start:i])
		start = i + 1
		if p == "" {
			continue
		}
		colon := strings.IndexByte(p, ':')
		if colon <= 0 {
			continue
		}
		prop := strings.TrimSpace(p[:colon])
		val := strings.TrimSpace(p[colon+1:])
		if prop != "" && val != "" {
			out = append(out, declRule{prop: prop, val: val})
		}
	}
	return out
}

func indexByteOutsideQuotes(s string, target byte) int {
	var inSingle, inDouble bool
	for i := 0; i < len(s); i++ {
		b := s[i]
		switch b {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		default:
			if b == target && !inSingle && !inDouble {
				return i
			}
		}
	}
	return -1
}

func findMatchingBrace(s string, openIdx int) int {
	var inSingle, inDouble bool
	depth := 0
	for i := openIdx; i < len(s); i++ {
		b := s[i]
		switch b {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '{':
			if !inSingle && !inDouble {
				depth++
			}
		case '}':
			if !inSingle && !inDouble {
				depth--
				if depth == 0 {
					return i
				}
			}
		}
	}
	return -1
}
