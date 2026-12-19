//go:build !js || !wasm

package testkit

import "strings"

// splitComplexCSS splits a selector into its compound selectors and the
// combinator between each pair: ' ' for descendant and '>' for child. A space
// or '>' inside [...] is part of the compound. It reports false for an empty
// compound, a leading, trailing or doubled combinator, or an unclosed '['.
func splitComplexCSS(q string) (parts []string, combs []byte, ok bool) {
	i := 0
	for {
		for i < len(q) && q[i] == ' ' {
			i++
		}
		start := i
		for i < len(q) && q[i] != ' ' && q[i] != '>' {
			if q[i] == '[' {
				end := strings.IndexByte(q[i:], ']')
				if end < 0 {
					return nil, nil, false
				}
				i += end
			}
			i++
		}
		if i == start {
			return nil, nil, false
		}
		parts = append(parts, q[start:i])
		for i < len(q) && q[i] == ' ' {
			i++
		}
		if i >= len(q) {
			return parts, combs, true
		}
		if q[i] == '>' {
			combs = append(combs, '>')
			i++
			for i < len(q) && q[i] == ' ' {
				i++
			}
			if i >= len(q) {
				return nil, nil, false
			}
			continue
		}
		combs = append(combs, ' ')
	}
}

// matchComplexCSS reports whether n matches the selector q, which may hold
// descendant and child combinators over the compounds matchSimpleCSS
// understands. A selector it cannot split matches nothing.
func matchComplexCSS(n *domNode, q string) bool {
	parts, combs, ok := splitComplexCSS(q)
	if !ok {
		return false
	}
	return matchComplexFrom(n, parts, combs, len(parts)-1)
}

// matchComplexFrom matches n against parts[k] and then the selector to its
// left. A child combinator needs the direct parent to match; a descendant
// combinator tries every ancestor, so a later ancestor is tried when an
// earlier one fails the rest of the selector.
func matchComplexFrom(n *domNode, parts []string, combs []byte, k int) bool {
	if !matchSimpleCSS(n, parts[k]) {
		return false
	}
	if k == 0 {
		return true
	}
	if combs[k-1] == '>' {
		p := n.parent
		return p != nil && p.kind == kindElement && matchComplexFrom(p, parts, combs, k-1)
	}
	for p := n.parent; p != nil; p = p.parent {
		if p.kind == kindElement && matchComplexFrom(p, parts, combs, k-1) {
			return true
		}
	}
	return false
}

// supportedSelector reports whether matchSelectorOrRole can evaluate q: comma
// separated complex selectors whose compounds are a tag or *, #id, .class and
// [attr] or [attr=value] (any mix), joined by descendant or child combinators.
// Pseudo-classes, sibling combinators and attribute operators such as ^= are
// not supported, so matching them would silently find nothing.
func supportedSelector(q string) bool {
	for _, part := range strings.Split(q, ",") {
		parts, _, ok := splitComplexCSS(strings.TrimSpace(part))
		if !ok {
			return false
		}
		for _, c := range parts {
			if !supportedCompound(c) {
				return false
			}
		}
	}
	return true
}

// supportedCompound reports whether c is a tag or *, followed by any number of
// #id, .class, [attr] and [attr=value] parts, each with a plain name.
func supportedCompound(c string) bool {
	for i := 0; i < len(c); {
		switch c[i] {
		case '#', '.':
			i++
			start := i
			for i < len(c) && isSelectorNameByte(c[i]) {
				i++
			}
			if i == start {
				return false
			}
		case '[':
			end := strings.IndexByte(c[i:], ']')
			if end < 0 {
				return false
			}
			inner := c[i+1 : i+end]
			name, _, _ := strings.Cut(inner, "=")
			if name = strings.TrimSpace(name); name == "" || !allSelectorNameBytes(name) {
				return false
			}
			i += end + 1
		default:
			if i != 0 {
				return false
			}
			if c[0] == '*' {
				i = 1
				continue
			}
			for i < len(c) && isSelectorNameByte(c[i]) {
				i++
			}
			if i == 0 {
				return false
			}
		}
	}
	return len(c) > 0
}

func allSelectorNameBytes(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isSelectorNameByte(s[i]) {
			return false
		}
	}
	return true
}

func isSelectorNameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '_'
}
