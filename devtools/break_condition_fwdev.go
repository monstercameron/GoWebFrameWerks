//go:build fwdev

package devtools

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// breakCond is a parsed "field op literal" condition. It is deliberately not an
// expression language: one named field is compared to one literal, so a condition sent
// from outside the page can only read the fields the call site already passed.
type breakCond struct {
	key    string
	op     string
	raw    string
	num    float64
	isNum  bool
	flag   bool
	isBool bool
}

// condOps lists the comparison operators, two-character ones first so "<=" is not read
// as "<".
var condOps = [...]string{"==", "!=", "<=", ">=", "<", ">"}

// parseCondition parses `field == value`, `!=`, `<`, `>`, `<=` or `>=`. The value is a
// number, true, false, a double-quoted Go string or a bare word. An empty text means no
// condition and returns nil.
func parseCondition(text string) (*breakCond, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	pos, op := -1, ""
	for i := 0; i < len(text) && pos < 0; i++ {
		for _, cand := range condOps {
			if strings.HasPrefix(text[i:], cand) {
				pos, op = i, cand
				break
			}
		}
	}
	if pos < 0 {
		return nil, errcode.New(errcode.DevtoolsBreakCondition, "condition needs one of ==, !=, <, >, <=, >=", nil)
	}
	key := strings.TrimSpace(text[:pos])
	rhs := strings.TrimSpace(text[pos+len(op):])
	if !validCondKey(key) {
		return nil, errcode.New(errcode.DevtoolsBreakCondition, "condition field name must be letters, digits and . _ - : / only", nil)
	}
	if rhs == "" {
		return nil, errcode.New(errcode.DevtoolsBreakCondition, "condition has no value after "+op, nil)
	}
	c := &breakCond{key: key, op: op, raw: rhs}
	switch {
	case rhs[0] == '"':
		s, err := strconv.Unquote(rhs)
		if err != nil {
			return nil, errcode.New(errcode.DevtoolsBreakCondition, "condition string value is not a valid quoted string", nil)
		}
		c.raw = s
		return c, nil
	case rhs == "true" || rhs == "false":
		c.isBool, c.flag = true, rhs == "true"
	}
	if n, err := strconv.ParseFloat(rhs, 64); err == nil {
		c.isNum, c.num = true, n
	} else if !c.isBool && !validCondKey(rhs) {
		return nil, errcode.New(errcode.DevtoolsBreakCondition, "condition value must be a number, true, false, a quoted string or a bare word", nil)
	}
	return c, nil
}

// validCondKey reports whether s is a non-empty run of ASCII letters, digits and . _ - : /.
func validCondKey(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '-', c == ':', c == '/':
		default:
			return false
		}
	}
	return true
}

// matches reports whether the first field named c.key satisfies the condition. A field
// the call site did not pass never matches, so a typo disables the break instead of
// firing it everywhere.
func (c *breakCond) matches(kv []Field) bool {
	for _, f := range kv {
		if f.key != c.key {
			continue
		}
		switch f.kind {
		case kindInt:
			return c.compareNum(float64(f.i))
		case kindFloat:
			return c.compareNum(f.f)
		case kindBool:
			return c.compareBool(f.i != 0)
		case kindStr:
			return c.compareStr(f.s)
		default:
			return c.compareStr(formatAny(f.a))
		}
	}
	return false
}

func (c *breakCond) compareNum(v float64) bool {
	if !c.isNum {
		return c.op == "!="
	}
	switch c.op {
	case "==":
		return v == c.num
	case "!=":
		return v != c.num
	case "<":
		return v < c.num
	case ">":
		return v > c.num
	case "<=":
		return v <= c.num
	default:
		return v >= c.num
	}
}

func (c *breakCond) compareBool(v bool) bool {
	if !c.isBool {
		return c.op == "!="
	}
	switch c.op {
	case "==":
		return v == c.flag
	case "!=":
		return v != c.flag
	default:
		return false
	}
}

func (c *breakCond) compareStr(v string) bool {
	switch c.op {
	case "==":
		return v == c.raw
	case "!=":
		return v != c.raw
	case "<":
		return v < c.raw
	case ">":
		return v > c.raw
	case "<=":
		return v <= c.raw
	default:
		return v >= c.raw
	}
}

// globMatch reports whether s matches pattern, where * matches any run of bytes
// (including dots) and ? matches exactly one byte. Everything else matches itself.
func globMatch(pattern, s string) bool {
	p, i := 0, 0
	star, mark := -1, 0
	for i < len(s) {
		switch {
		case p < len(pattern) && (pattern[p] == '?' || pattern[p] == s[i]) && pattern[p] != '*':
			p++
			i++
		case p < len(pattern) && pattern[p] == '*':
			star, mark = p, i
			p++
		case star >= 0:
			p = star + 1
			mark++
			i = mark
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}
