package css

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Token represents a validated CSS custom property reference with an optional
// fallback value.
type Token struct {
	name     string
	fallback string
}

// Name returns the CSS custom property name (e.g. "--win-navy").
func (t Token) Name() string {
	return t.name
}

// Ref returns the CSS var(...) reference (e.g. "var(--win-navy)" or
// "var(--win-navy, #000080)" when a fallback is set).
func (t Token) Ref() string {
	if t.name == "" {
		return ""
	}
	if t.fallback != "" {
		return "var(" + t.name + ", " + t.fallback + ")"
	}
	return "var(" + t.name + ")"
}

// WithFallback returns a copy of t carrying a validated CSS fallback value.
func (t Token) WithFallback(fallback string) Token {
	mustValidVarName(t.name)
	mustValidCSSValue(fallback)
	return Token{name: t.name, fallback: fallback}
}

// Length returns t as a typed css.Length (e.g. for Padding, Gap, Width, Radius).
func (t Token) Length() Length {
	mustValidVarName(t.name)
	return Length(t.Ref())
}

// Color returns a color Rule referencing this token.
func (t Token) Color() Rule {
	mustValidVarName(t.name)
	return Color(t.Ref())
}

// Bg returns a background-color Rule referencing this token.
func (t Token) Bg() Rule {
	mustValidVarName(t.name)
	return Bg(t.Ref())
}

// BorderColor returns a border-color Rule referencing this token.
func (t Token) BorderColor() Rule {
	mustValidVarName(t.name)
	return BorderColor(t.Ref())
}

// FontFamily returns a font-family Rule referencing this token.
func (t Token) FontFamily() Rule {
	mustValidVarName(t.name)
	return FontFamily(t.Ref())
}

// Shadow returns a box-shadow Rule referencing this token.
func (t Token) Shadow() Rule {
	mustValidVarName(t.name)
	return Shadow(t.Ref())
}

// TokenSet manages a validated namespace of CSS custom-property design tokens
// that emit :root declarations and attribute-scoped theme overrides.
type TokenSet struct {
	varPrefix string
	decls     []VarDecl
	byName    map[string]int
}

func normalizeTokenPrefix(prefix string) string {
	if prefix == "" {
		return "--"
	}
	core := strings.TrimPrefix(prefix, "--")
	core = strings.TrimSuffix(core, "-")
	if core == "" {
		panic(errcode.New(errcode.SecRawCSSEscape, "css token prefix must contain at least one identifier character", nil))
	}
	mustValidVarName("--" + core)
	return "--" + core + "-"
}

// NewTokens constructs a validated TokenSet for prefix and defs.
//
// prefix may be a short namespace such as "win" (emitting "--win-*"), "--win",
// or "" (emitting "--*"). Each VarDecl.Name may be a short name ("navy") or a
// full custom property name ("--win-navy"). Invalid prefixes, names, or values
// panic with errcode.SecRawCSSEscape.
func NewTokens(prefix string, defs ...VarDecl) *TokenSet {
	ts := &TokenSet{
		varPrefix: normalizeTokenPrefix(prefix),
		decls:     make([]VarDecl, 0, len(defs)),
		byName:    make(map[string]int, len(defs)),
	}
	for _, d := range defs {
		name := ts.resolveName(d.Name)
		mustValidCSSValue(d.Value)
		if idx, exists := ts.byName[name]; exists {
			ts.decls[idx].Value = d.Value
			continue
		}
		ts.byName[name] = len(ts.decls)
		ts.decls = append(ts.decls, VarDecl{Name: name, Value: d.Value})
	}
	// Recorded here so a token traces to where its value is written, not to the
	// later TokenSet.Global call that emits it.
	if devhook.Enabled {
		recordTokens(":root", ts.decls)
	}
	return ts
}

func (ts *TokenSet) resolveName(name string) string {
	if name == "" {
		panic(errcode.New(errcode.SecRawCSSEscape, "css token name must not be empty", nil))
	}
	var full string
	if strings.HasPrefix(name, "--") {
		full = name
	} else {
		prefix := "--"
		if ts != nil && ts.varPrefix != "" {
			prefix = ts.varPrefix
		}
		full = prefix + name
	}
	mustValidVarName(full)
	return full
}

// Global returns a GlobalRule emitting all token declarations on :root inside
// @layer fw-tokens, ready for app.WithGlobalCSS(...).
func (ts *TokenSet) Global() GlobalRule {
	if ts == nil || len(ts.decls) == 0 {
		return RootVars()
	}
	return RootVars(ts.decls...)
}

// Theme returns a GlobalRule overriding tokens for elements matching
// [attr="val"] (or [attr] when val is empty) inside @layer fw-tokens.
// Override names may be short names ("navy") or full "--prefix-name" names.
func (ts *TokenSet) Theme(attr, val string, overrides ...VarDecl) GlobalRule {
	if err := validatePropName(attr); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, "css token theme attribute name is invalid: "+err.Error(), err))
	}
	selector := "[" + attr + "]"
	if val != "" {
		if err := validateThemeAttrValue(val); err != nil {
			panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
		}
		selector = `[` + attr + `="` + val + `"]`
	}
	if len(overrides) == 0 {
		return Theme(selector)
	}
	resolved := make([]VarDecl, len(overrides))
	for i, ov := range overrides {
		name := ts.resolveName(ov.Name)
		mustValidCSSValue(ov.Value)
		resolved[i] = VarDecl{Name: name, Value: ov.Value}
	}
	return Theme(selector, resolved...)
}

func validateThemeAttrValue(val string) error {
	for i := 0; i < len(val); i++ {
		b := val[i]
		if b < 0x20 || b == 0x7f || b == '"' || b == '\'' || b == '\\' || b == ';' || b == '{' || b == '}' || b == '<' || b == '>' || b == ']' {
			return errcode.New(errcode.SecRawCSSEscape, "css token theme attribute value contains disallowed character", nil)
		}
	}
	return nil
}

// Token looks up a token by short name (e.g. "navy") or full custom property
// name (e.g. "--win-navy") and returns a Token with its var(--...) reference.
func (ts *TokenSet) Token(name string) Token {
	full := ts.resolveName(name)
	return Token{name: full}
}

// Decls returns a copy of all normalized VarDecl entries in declaration order.
func (ts *TokenSet) Decls() []VarDecl {
	if ts == nil || len(ts.decls) == 0 {
		return nil
	}
	out := make([]VarDecl, len(ts.decls))
	copy(out, ts.decls)
	return out
}
