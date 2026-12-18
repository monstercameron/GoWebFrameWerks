package i18n

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

const maxICUDepth = 32

type icuBranch struct {
	selector string
	body     string
}

type icuBlock struct {
	argName  string
	kind     string // "select" or "plural"
	offset   float64
	branches []icuBranch
}

// formatMessage evaluates ICU MessageFormat select/plural blocks (including
// arbitrary nesting and # substitution), {name} placeholders, and {{ / }}
// escaped braces in a single zero-regexp pass.
func formatMessage(ruleLocale, formatLocale, tmpl string, args []Arg, extra Arg, hasExtra bool) string {
	if !strings.ContainsAny(tmpl, "{}") {
		return tmpl
	}
	var sb strings.Builder
	sb.Grow(len(tmpl))
	evalICU(&sb, ruleLocale, formatLocale, tmpl, args, extra, hasExtra, "", false, 0)
	return sb.String()
}

func evalICU(
	sb *strings.Builder,
	ruleLocale string,
	formatLocale string,
	tmpl string,
	args []Arg,
	extra Arg,
	hasExtra bool,
	poundVal string,
	hasPound bool,
	depth int,
) {
	if depth > maxICUDepth {
		sb.WriteString(tmpl)
		return
	}

	n := len(tmpl)
	i := 0
	for i < n {
		c := tmpl[i]
		if hasPound && c == '#' {
			sb.WriteString(poundVal)
			i++
			continue
		}
		if hasPound && c == '\'' {
			if i+1 < n && tmpl[i+1] == '\'' {
				sb.WriteByte('\'')
				i += 2
				continue
			}
			if i+1 < n && isICUSyntaxChar(tmpl[i+1]) {
				i++ // skip opening quote
				for i < n {
					if tmpl[i] == '\'' {
						if i+1 < n && tmpl[i+1] == '\'' {
							sb.WriteByte('\'')
							i += 2
							continue
						}
						i++ // skip closing quote
						break
					}
					sb.WriteByte(tmpl[i])
					i++
				}
				continue
			}
			sb.WriteByte('\'')
			i++
			continue
		}
		if c == '{' {
			if i+1 < n && tmpl[i+1] == '{' {
				sb.WriteByte('{')
				i += 2
				continue
			}
			// Check for simple {name} placeholder first.
			if end, name, ok := trySimplePlaceholder(tmpl, i); ok {
				if val, found := findArg(args, extra, hasExtra, name); found {
					sb.WriteString(val)
				} else {
					sb.WriteString(tmpl[i : end+1])
				}
				i = end + 1
				continue
			}
			// Check for ICU complex block {arg, select|plural, ...}.
			if end, blk, ok := parseICUBlock(tmpl, i); ok {
				evalICUBlock(sb, ruleLocale, formatLocale, blk, args, extra, hasExtra, poundVal, hasPound, depth+1)
				i = end + 1
				continue
			}
			sb.WriteByte('{')
			i++
			continue
		}
		if c == '}' {
			if i+1 < n && tmpl[i+1] == '}' {
				sb.WriteByte('}')
				i += 2
				continue
			}
			sb.WriteByte('}')
			i++
			continue
		}

		// Plain text run.
		start := i
		i++
		for i < n {
			ch := tmpl[i]
			if ch == '{' || ch == '}' || (hasPound && (ch == '#' || ch == '\'')) {
				break
			}
			i++
		}
		sb.WriteString(tmpl[start:i])
	}
}

func isICUSyntaxChar(c byte) bool {
	return c == '{' || c == '}' || c == '#'
}

func isASCIISpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// trySimplePlaceholder checks whether tmpl[start:] begins with a plain {name}
// placeholder containing no nested '{' or ','.
func trySimplePlaceholder(tmpl string, start int) (end int, name string, ok bool) {
	for j := start + 1; j < len(tmpl); j++ {
		c := tmpl[j]
		if c == '}' {
			return j, tmpl[start+1 : j], true
		}
		if c == '{' || c == ',' {
			return 0, "", false
		}
	}
	return 0, "", false
}

// parseICUBlock parses an ICU select or plural block starting at tmpl[start] == '{'.
func parseICUBlock(tmpl string, start int) (end int, blk icuBlock, ok bool) {
	n := len(tmpl)
	i := start + 1
	i = skipSpaces(tmpl, i)

	argStart := i
	for i < n && !isASCIISpace(tmpl[i]) && tmpl[i] != ',' && tmpl[i] != '{' && tmpl[i] != '}' {
		i++
	}
	argName := tmpl[argStart:i]
	if argName == "" {
		return 0, icuBlock{}, false
	}

	i = skipSpaces(tmpl, i)
	if i >= n || tmpl[i] != ',' {
		return 0, icuBlock{}, false
	}
	i++ // skip ','

	i = skipSpaces(tmpl, i)
	kindStart := i
	for i < n && !isASCIISpace(tmpl[i]) && tmpl[i] != ',' && tmpl[i] != '{' && tmpl[i] != '}' {
		i++
	}
	kind := tmpl[kindStart:i]
	if kind != "select" && kind != "plural" {
		return 0, icuBlock{}, false
	}

	i = skipSpaces(tmpl, i)
	if i >= n || tmpl[i] != ',' {
		return 0, icuBlock{}, false
	}
	i++ // skip ','

	var offset float64
	i = skipSpaces(tmpl, i)
	if kind == "plural" && strings.HasPrefix(tmpl[i:], "offset:") {
		i += len("offset:")
		offStart := i
		for i < n && !isASCIISpace(tmpl[i]) && tmpl[i] != '{' && tmpl[i] != '}' {
			i++
		}
		parsedOff, err := strconv.ParseFloat(tmpl[offStart:i], 64)
		if err != nil {
			return 0, icuBlock{}, false
		}
		offset = parsedOff
	}

	var branches []icuBranch
	for {
		i = skipSpaces(tmpl, i)
		if i >= n {
			return 0, icuBlock{}, false
		}
		if tmpl[i] == '}' {
			if len(branches) == 0 {
				return 0, icuBlock{}, false
			}
			return i, icuBlock{
				argName:  argName,
				kind:     kind,
				offset:   offset,
				branches: branches,
			}, true
		}

		selStart := i
		for i < n && !isASCIISpace(tmpl[i]) && tmpl[i] != '{' && tmpl[i] != '}' {
			i++
		}
		selector := tmpl[selStart:i]
		if selector == "" {
			return 0, icuBlock{}, false
		}

		i = skipSpaces(tmpl, i)
		if i >= n || tmpl[i] != '{' {
			return 0, icuBlock{}, false
		}
		bodyStart := i + 1
		closeIdx, found := findMatchingBrace(tmpl, i)
		if !found {
			return 0, icuBlock{}, false
		}
		branches = append(branches, icuBranch{
			selector: selector,
			body:     tmpl[bodyStart:closeIdx],
		})
		i = closeIdx + 1
	}
}

func skipSpaces(s string, i int) int {
	for i < len(s) && isASCIISpace(s[i]) {
		i++
	}
	return i
}

// findMatchingBrace locates the '}' matching the '{' at s[openIdx], tracking
// nested brace depth and respecting ICU apostrophe escapes ('{', '}', '#').
func findMatchingBrace(s string, openIdx int) (int, bool) {
	depth := 0
	n := len(s)
	for i := openIdx; i < n; i++ {
		c := s[i]
		if c == '\'' && i+1 < n {
			if s[i+1] == '\'' {
				i++
				continue
			}
			if isICUSyntaxChar(s[i+1]) {
				i += 2
				for i < n {
					if s[i] == '\'' {
						if i+1 < n && s[i+1] == '\'' {
							i += 2
							continue
						}
						break
					}
					i++
				}
				continue
			}
		}
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}

func evalICUBlock(
	sb *strings.Builder,
	ruleLocale string,
	formatLocale string,
	blk icuBlock,
	args []Arg,
	extra Arg,
	hasExtra bool,
	poundVal string,
	hasPound bool,
	depth int,
) {
	rawVal, _ := findArg(args, extra, hasExtra, blk.argName)

	switch blk.kind {
	case "select":
		chosen, ok := selectBranch(blk.branches, rawVal)
		if !ok {
			return
		}
		evalICU(sb, ruleLocale, formatLocale, chosen, args, extra, hasExtra, poundVal, hasPound, depth)

	case "plural":
		num := parseICUNumber(rawVal)
		adj := num - blk.offset
		chosen, ok := selectPluralBranch(ruleLocale, blk.branches, num, adj)
		if !ok {
			return
		}
		formatted := intl.FormatNumber(formatLocale, adj, intl.NumberOptions{})
		evalICU(sb, ruleLocale, formatLocale, chosen, args, extra, hasExtra, formatted, true, depth)
	}
}

func selectBranch(branches []icuBranch, val string) (string, bool) {
	var other string
	hasOther := false
	for _, br := range branches {
		if br.selector == val {
			return br.body, true
		}
		if br.selector == "other" && !hasOther {
			other = br.body
			hasOther = true
		}
	}
	return other, hasOther
}

func selectPluralBranch(locale string, branches []icuBranch, rawNum, adjNum float64) (string, bool) {
	// 1. Exact numeric match (=0, =1, =2, ...) against rawNum before offset.
	for _, br := range branches {
		if len(br.selector) > 1 && br.selector[0] == '=' {
			if target, err := strconv.ParseFloat(br.selector[1:], 64); err == nil && target == rawNum {
				return br.body, true
			}
		}
	}

	// 2. CLDR plural category match against offset-adjusted number.
	cat := string(intl.PluralRule(locale, adjNum))
	var other string
	hasOther := false
	for _, br := range branches {
		if br.selector == cat {
			return br.body, true
		}
		if br.selector == "other" && !hasOther {
			other = br.body
			hasOther = true
		}
	}
	return other, hasOther
}

func parseICUNumber(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}
	// Strip ASCII thousands grouping commas (e.g. "1,250" -> "1250").
	if strings.ContainsRune(s, ',') {
		cleaned := strings.ReplaceAll(s, ",", "")
		if v, err := strconv.ParseFloat(cleaned, 64); err == nil {
			return v
		}
	}
	return 0
}
