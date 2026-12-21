package css

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Global emits rules for selector as a global stylesheet rule inside the
// given cascade layer. Use it for styles that apply to elements the framework
// does not render, or to a selector list, for example
// css.Global(css.LayerBase, "nav, .toolbar", css.DisplayNone()). Variants in
// rules wrap the whole selector list as :is(selector), so they apply to every
// selector in the list. Values pass the same checks as css.Decls. Global panics
// with a FW-* error for an unknown layer or an unsafe selector.
func Global(layer Layer, selector string, rules ...Rule) GlobalRule {
	return globalScoped(layer, "", selector, rules)
}

// GlobalMedia is Global wrapped in @media query. The query is validated like
// the one passed to Media.
func GlobalMedia(layer Layer, query, selector string, rules ...Rule) GlobalRule {
	if err := validateSelectorOrQuery(query); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
	return globalScoped(layer, query, selector, rules)
}

func globalScoped(layer Layer, query, selector string, rules []Rule) GlobalRule {
	layerName := layer.String()
	if layerName == "" {
		panic(errcode.New(errcode.SecRawCSSEscape, "invalid cascade layer for Global", nil))
	}
	if err := validateGlobalSelector(selector); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
	var acc ruleAccumulator
	acc.collect(nil, "", false, rules)
	var b strings.Builder
	b.WriteString("@layer ")
	b.WriteString(layerName)
	b.WriteByte('{')
	if query != "" {
		b.WriteString("@media ")
		b.WriteString(query)
		b.WriteByte('{')
	}
	if len(acc.baseDecls) > 0 {
		b.WriteString(selector)
		b.WriteByte('{')
		writeDecls(&b, acc.baseDecls)
		b.WriteByte('}')
	}
	// Why: :is() keeps a variant suffix such as :hover attached to every
	// selector in a list, where appending it to the raw list would only
	// reach the last one.
	for _, v := range acc.variants {
		if len(v.decls) == 0 {
			continue
		}
		for _, at := range v.atRules {
			b.WriteString(at)
			b.WriteByte('{')
		}
		b.WriteString(":is(")
		b.WriteString(selector)
		b.WriteByte(')')
		b.WriteString(v.suffix)
		b.WriteByte('{')
		writeDecls(&b, v.decls)
		b.WriteByte('}')
		for range v.atRules {
			b.WriteByte('}')
		}
	}
	if query != "" {
		b.WriteByte('}')
	}
	b.WriteByte('}')
	if devhook.Enabled {
		recordGlobal(layerName, query, selector, &acc, sheetParts(nil, rules))
	}
	rendered := EscapeCSS(b.String())
	return globalRuleFunc(func() string { return rendered })
}

// validateGlobalSelector checks a selector list with byte-level ASCII rules
// (no regexp). It rejects bytes that end the rule block or open a comment,
// string or escape, control characters, and any unbalanced ( ) or [ ] or
// quote, so the selector cannot escape its block.
func validateGlobalSelector(s string) error {
	if trimASCIIWS(s) == "" {
		return errcode.New(errcode.SecRawCSSEscape, "global selector must not be empty", nil)
	}
	var stack [16]byte
	open := stack[:0]
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c < 0x20 || c == 0x7f:
			return errcode.New(errcode.SecRawCSSEscape, "global selector contains a control character", nil)
		case c == '{' || c == '}' || c == ';' || c == '<' || c == '@' || c == '\\' || c == '/' || c == '!':
			return errcode.New(errcode.SecRawCSSEscape, "global selector contains a reserved character", nil)
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(' || c == '[':
			open = append(open, c)
		case c == ')' || c == ']':
			want := byte('(')
			if c == ']' {
				want = '['
			}
			if len(open) == 0 || open[len(open)-1] != want {
				return errcode.New(errcode.SecRawCSSEscape, "global selector has unbalanced brackets", nil)
			}
			open = open[:len(open)-1]
		}
	}
	if quote != 0 || len(open) != 0 {
		return errcode.New(errcode.SecRawCSSEscape, "global selector has an unclosed quote or bracket", nil)
	}
	return nil
}
