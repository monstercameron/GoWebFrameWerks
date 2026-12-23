//go:build !js || !wasm

package testkit

import (
	"slices"
	"strings"
)

// attrSelector is a parsed [name], [name=value] or [name op value] selector. op
// is the character before '=' ('^', '$', '*', '~' or '|'), '=' for a plain
// comparison and 0 for a test of presence.
type attrSelector struct {
	name, value string
	op          byte
	foldCase    bool
}

// attrSelectorLen returns the length of the attribute selector at the start of
// s, including both brackets, or 0 when it is not closed. A bracket inside a
// quoted value does not close it.
func attrSelectorLen(s string) int {
	var quote byte
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == ']':
			return i + 1
		}
	}
	return 0
}

// parseAttrSelector parses the attribute selector at the start of s and returns
// its length. It reports false for syntax that matches cannot evaluate.
func parseAttrSelector(s string) (sel attrSelector, n int, ok bool) {
	n = attrSelectorLen(s)
	if n == 0 {
		return sel, 0, false
	}
	name, value, hasValue := strings.Cut(s[1:n-1], "=")
	if hasValue {
		sel.op = '='
		if k := len(name) - 1; k >= 0 && strings.IndexByte("^$*~|", name[k]) >= 0 {
			sel.op, name = name[k], name[:k]
		}
		if sel.value, sel.foldCase, ok = parseAttrValue(strings.TrimSpace(value)); !ok {
			return sel, 0, false
		}
	}
	sel.name = strings.TrimSpace(name)
	if sel.name == "" || !allAttrNameBytes(sel.name) {
		return sel, 0, false
	}
	return sel, n, true
}

// parseAttrValue reads a value, quoted or not, and the flag i or s after it.
func parseAttrValue(s string) (value string, foldCase, ok bool) {
	rest := ""
	if s != "" && (s[0] == '"' || s[0] == '\'') {
		end := strings.IndexByte(s[1:], s[0])
		if end < 0 {
			return "", false, false
		}
		value, rest = s[1:1+end], strings.TrimSpace(s[2+end:])
	} else {
		value, rest, _ = strings.Cut(s, " ")
		rest = strings.TrimSpace(rest)
		if strings.ContainsAny(value, `"'`) {
			return "", false, false
		}
	}
	switch rest {
	case "", "s", "S":
		return value, false, true
	case "i", "I":
		return value, true, true
	}
	return "", false, false
}

// matches reports whether n has the attribute with a value that fits, by the
// rules of CSS: an empty value fits none of ^=, $=, *= and ~=.
func (s attrSelector) matches(n *domNode) bool {
	have, ok := nodeAttrLocked(n, s.name)
	if s.op == 0 || !ok {
		return ok
	}
	want := s.value
	if s.foldCase {
		have, want = strings.ToLower(have), strings.ToLower(want)
	}
	switch s.op {
	case '=':
		return have == want
	case '^':
		return want != "" && strings.HasPrefix(have, want)
	case '$':
		return want != "" && strings.HasSuffix(have, want)
	case '*':
		return want != "" && strings.Contains(have, want)
	case '~':
		return want != "" && slices.Contains(strings.Fields(have), want)
	default: // '|'
		return have == want || strings.HasPrefix(have, want+"-")
	}
}

// nodeAttrLocked returns attribute name of n as a browser holds it: class comes
// from the class list, and a boolean attribute that is set has the value "".
func nodeAttrLocked(n *domNode, name string) (string, bool) {
	if v, ok := n.attrs[name]; ok {
		return v, true
	}
	if n.bools[name] {
		return "", true
	}
	if name == "class" && len(n.classes) > 0 {
		return strings.Join(n.classes, " "), true
	}
	return "", false
}

// splitSelectorList splits q at the commas that are not inside an attribute
// selector.
func splitSelectorList(q string) []string {
	var parts []string
	start := 0
	for i := 0; i < len(q); {
		if q[i] == '[' {
			if n := attrSelectorLen(q[i:]); n > 0 {
				i += n
				continue
			}
		}
		if q[i] == ',' {
			parts = append(parts, q[start:i])
			start = i + 1
		}
		i++
	}
	return append(parts, q[start:])
}

// allAttrNameBytes reports whether s is a plain attribute name. A colon, as in
// xlink:href, is taken too, although CSS wants it escaped.
func allAttrNameBytes(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isSelectorNameByte(s[i]) && s[i] != ':' {
			return false
		}
	}
	return true
}
