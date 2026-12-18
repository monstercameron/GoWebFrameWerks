package devserver

import (
	"fmt"
	"sort"
	"strings"
)

// DevParityConfig configures dev/prod build-tag and CSS parity checks so
// `fw dev` can execute production code paths while keeping dev diagnostics active.
type DevParityConfig struct {
	ProdParity        bool
	ExtraBuildTags    []string
	ValidateCSSParity bool
}

// ResolveDevBuildTags returns a deduplicated, deterministic build-tag list for `fw dev`.
// When ProdParity is true, it includes "production" alongside "fwdev" so dev builds
// exercise exact production tw/CSS/runtime paths while retaining dev diagnostics.
// When ProdParity is false, it preserves the default "fwdev" tag plus ExtraBuildTags.
func ResolveDevBuildTags(cfg DevParityConfig) []string {
	seen := make(map[string]struct{})
	var base []string
	if cfg.ProdParity {
		base = []string{"production", "fwdev"}
	} else {
		base = []string{"fwdev"}
	}

	out := make([]string, 0, len(base)+len(cfg.ExtraBuildTags))
	for _, tag := range base {
		seen[tag] = struct{}{}
		out = append(out, tag)
	}

	var extras []string
	for _, raw := range cfg.ExtraBuildTags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if _, dup := seen[tag]; dup {
			continue
		}
		seen[tag] = struct{}{}
		extras = append(extras, tag)
	}
	sort.Strings(extras)
	out = append(out, extras...)
	return out
}

// VerifyCSSParity compares normalized CSS selectors, rules, and custom properties
// between dev and prod compilation passes. It returns a deterministic list of
// missing or drifted entries, or nil when dev and prod CSS are equivalent.
func VerifyCSSParity(devCSS, prodCSS string) []string {
	devRules := parseCSSParityRules(devCSS)
	prodRules := parseCSSParityRules(prodCSS)

	allSelectors := make(map[string]struct{}, len(devRules)+len(prodRules))
	for sel := range devRules {
		allSelectors[sel] = struct{}{}
	}
	for sel := range prodRules {
		allSelectors[sel] = struct{}{}
	}

	sortedSelectors := make([]string, 0, len(allSelectors))
	for sel := range allSelectors {
		sortedSelectors = append(sortedSelectors, sel)
	}
	sort.Strings(sortedSelectors)

	var diffs []string
	for _, sel := range sortedSelectors {
		devDecls, hasDev := devRules[sel]
		prodDecls, hasProd := prodRules[sel]
		if hasProd && !hasDev {
			diffs = append(diffs, fmt.Sprintf("missing selector in dev: %s", sel))
			continue
		}
		if hasDev && !hasProd {
			diffs = append(diffs, fmt.Sprintf("missing selector in prod: %s", sel))
			continue
		}

		allProps := make(map[string]struct{}, len(devDecls)+len(prodDecls))
		for prop := range devDecls {
			allProps[prop] = struct{}{}
		}
		for prop := range prodDecls {
			allProps[prop] = struct{}{}
		}
		sortedProps := make([]string, 0, len(allProps))
		for prop := range allProps {
			sortedProps = append(sortedProps, prop)
		}
		sort.Strings(sortedProps)

		for _, prop := range sortedProps {
			devVal, devOK := devDecls[prop]
			prodVal, prodOK := prodDecls[prop]
			kind := "declaration"
			if strings.HasPrefix(prop, "--") {
				kind = "custom property"
			}
			switch {
			case prodOK && !devOK:
				diffs = append(diffs, fmt.Sprintf("missing %s in dev: %s {%s}", kind, sel, prop))
			case devOK && !prodOK:
				diffs = append(diffs, fmt.Sprintf("missing %s in prod: %s {%s}", kind, sel, prop))
			case devVal != prodVal:
				diffs = append(diffs, fmt.Sprintf("drifted %s: %s {%s} dev=%s prod=%s", kind, sel, prop, devVal, prodVal))
			}
		}
	}

	return diffs
}

// parseCSSParityRules parses CSS into a map of normalized selector (including any
// enclosing at-rule context) -> map of normalized property -> normalized value.
func parseCSSParityRules(src string) map[string]map[string]string {
	cleaned := stripCSSComments(src)
	rules := make(map[string]map[string]string)
	parseCSSBlock(cleaned, nil, rules)
	return rules
}

func parseCSSBlock(src string, context []string, out map[string]map[string]string) {
	n := len(src)
	i := 0
	for i < n {
		// Skip whitespace and stray semicolons.
		for i < n && (isCSSSpace(src[i]) || src[i] == ';') {
			i++
		}
		if i >= n {
			break
		}

		// Read prelude until '{' or ';'.
		start := i
		inQuote := byte(0)
		escaped := false
		delim := byte(0)
		for i < n {
			ch := src[i]
			if inQuote != 0 {
				if escaped {
					escaped = false
				} else if ch == '\\' {
					escaped = true
				} else if ch == inQuote {
					inQuote = 0
				}
				i++
				continue
			}
			if ch == '"' || ch == '\'' {
				inQuote = ch
				i++
				continue
			}
			if ch == '{' || ch == ';' {
				delim = ch
				break
			}
			i++
		}
		if i >= n || delim == 0 {
			break
		}
		prelude := normalizeCSSSelector(src[start:i])
		i++ // consume '{' or ';'
		if delim == ';' {
			// Standalone statement like @import / @charset.
			continue
		}

		// Find matching closing brace.
		bodyStart := i
		depth := 1
		inQuote = 0
		escaped = false
		for i < n && depth > 0 {
			ch := src[i]
			if inQuote != 0 {
				if escaped {
					escaped = false
				} else if ch == '\\' {
					escaped = true
				} else if ch == inQuote {
					inQuote = 0
				}
				i++
				continue
			}
			if ch == '"' || ch == '\'' {
				inQuote = ch
				i++
				continue
			}
			if ch == '{' {
				depth++
			} else if ch == '}' {
				depth--
				if depth == 0 {
					break
				}
			}
			i++
		}
		body := src[bodyStart:i]
		if i < n && src[i] == '}' {
			i++
		}
		if prelude == "" {
			continue
		}

		if strings.HasPrefix(prelude, "@") && hasUnquotedChar(body, '{') {
			nextCtx := append(append([]string(nil), context...), prelude)
			parseCSSBlock(body, nextCtx, out)
			continue
		}

		fullSel := prelude
		if len(context) > 0 {
			fullSel = strings.Join(context, " > ") + " > " + prelude
		}
		decls := parseCSSDeclarations(body)
		if len(decls) == 0 {
			if _, exists := out[fullSel]; !exists {
				out[fullSel] = make(map[string]string)
			}
			continue
		}
		existing := out[fullSel]
		if existing == nil {
			existing = make(map[string]string, len(decls))
			out[fullSel] = existing
		}
		for k, v := range decls {
			existing[k] = v
		}
	}
}

func parseCSSDeclarations(body string) map[string]string {
	decls := make(map[string]string)
	for _, part := range splitCSSUnquoted(body, ';') {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		colon := indexUnquotedChar(part, ':')
		if colon <= 0 {
			continue
		}
		prop := strings.ToLower(strings.TrimSpace(part[:colon]))
		val := normalizeCSSValue(part[colon+1:])
		if prop == "" {
			continue
		}
		decls[prop] = val
	}
	return decls
}

func stripCSSComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	inQuote := byte(0)
	escaped := false
	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inQuote != 0 {
			b.WriteByte(ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			b.WriteByte(ch)
			continue
		}
		if ch == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				break
			}
			b.WriteByte(' ')
			i = i + 2 + end + 1
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func normalizeCSSSelector(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	joined := strings.Join(fields, " ")
	// Normalize comma spacing outside quotes.
	var b strings.Builder
	b.Grow(len(joined))
	inQuote := byte(0)
	escaped := false
	for i := 0; i < len(joined); i++ {
		ch := joined[i]
		if inQuote != 0 {
			b.WriteByte(ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			b.WriteByte(ch)
			continue
		}
		if ch == ',' {
			// Trim trailing space before comma.
			if b.Len() > 0 && b.String()[b.Len()-1] == ' ' {
				tmp := strings.TrimRight(b.String(), " ")
				b.Reset()
				b.WriteString(tmp)
			}
			b.WriteString(", ")
			for i+1 < len(joined) && joined[i+1] == ' ' {
				i++
			}
			continue
		}
		b.WriteByte(ch)
	}
	return strings.TrimSpace(b.String())
}

func normalizeCSSValue(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	inQuote := byte(0)
	escaped := false
	prevSpace := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			b.WriteByte(ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == inQuote {
				inQuote = 0
			}
			prevSpace = false
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			b.WriteByte(ch)
			prevSpace = false
			continue
		}
		if isCSSSpace(ch) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteByte(ch)
	}
	return strings.TrimSpace(b.String())
}

func splitCSSUnquoted(s string, sep byte) []string {
	var parts []string
	start := 0
	inQuote := byte(0)
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == sep {
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func indexUnquotedChar(s string, target byte) int {
	inQuote := byte(0)
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == target {
			return i
		}
	}
	return -1
}

func hasUnquotedChar(s string, target byte) bool {
	return indexUnquotedChar(s, target) >= 0
}

func isCSSSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}
