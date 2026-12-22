package css

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

type globalRuleFunc func() string

func (globalRuleFunc) globalRule() {}

// Reset emits a base reset rule into @layer fw-reset targeting *,*::before,*::after,
// along with [hidden]{display:none!important} so HTML hidden attributes override
// utility display rules.
func Reset(rules ...Rule) GlobalRule {
	var acc ruleAccumulator
	acc.collect(nil, "", false, rules)
	var b strings.Builder
	if len(acc.baseDecls) > 0 {
		b.WriteString("*,*::before,*::after{")
		writeDecls(&b, acc.baseDecls)
		b.WriteString("}")
	}
	for _, v := range acc.variants {
		if len(v.decls) == 0 {
			continue
		}
		for _, at := range v.atRules {
			b.WriteString(at)
			b.WriteByte('{')
		}
		b.WriteString("*")
		b.WriteString(v.suffix)
		b.WriteByte('{')
		writeDecls(&b, v.decls)
		b.WriteByte('}')
		for range v.atRules {
			b.WriteByte('}')
		}
	}
	b.WriteString("[hidden]{display:none!important}")
	return globalLayerRule{layer: "fw-reset", body: b.String()}
}

// RootVars emits CSS custom properties on :root inside @layer fw-tokens.
func RootVars(vars ...VarDecl) GlobalRule {
	return Theme(":root", vars...)
}

// Theme emits CSS custom properties on selector inside @layer fw-tokens.
func Theme(selector string, vars ...VarDecl) GlobalRule {
	if err := validateSelectorOrQuery(selector); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
	if len(vars) == 0 {
		return globalRuleFunc(func() string { return "" })
	}
	var b strings.Builder
	b.WriteString(selector)
	b.WriteByte('{')
	for i, v := range vars {
		mustValidVarName(v.Name)
		mustValidCSSValue(v.Value)
		if i > 0 {
			b.WriteByte(';')
		}
		b.WriteString(v.Name)
		b.WriteByte(':')
		b.WriteString(v.Value)
	}
	b.WriteByte('}')
	if devhook.Enabled {
		recordTokens(selector, vars)
	}
	return globalLayerRule{layer: "fw-tokens", body: b.String()}
}

// FontFace emits an @font-face rule after validating all descriptors against
// CSS injection and unsafe src URL schemes.
func FontFace(ff FontFaceDef) GlobalRule {
	var b strings.Builder
	b.WriteString("@font-face{")
	wrote := false
	writeField := func(prop, val string) {
		if val == "" {
			return
		}
		if prop == "src" {
			if err := validateFontSrc(val); err != nil {
				panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
			}
		} else {
			mustValidCSSValue(val)
		}
		if wrote {
			b.WriteByte(';')
		}
		wrote = true
		b.WriteString(prop)
		b.WriteByte(':')
		b.WriteString(val)
	}
	writeField("font-family", ff.Family)
	writeField("src", ff.Src)
	writeField("font-weight", ff.Weight)
	writeField("font-style", ff.Style)
	writeField("font-display", ff.Display)
	writeField("unicode-range", ff.UnicodeRange)
	b.WriteByte('}')
	if !wrote {
		return globalRuleFunc(func() string { return "" })
	}
	rendered := EscapeCSS(b.String())
	return globalRuleFunc(func() string { return rendered })
}

// ImportLayered emits a layered @import rule targeting the given cascade Layer.
func ImportLayered(url string, layer Layer) GlobalRule {
	if err := validateImportURL(url); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
	layerName := layer.String()
	if layerName == "" {
		panic(errcode.New(errcode.SecRawCSSEscape, "invalid cascade layer for ImportLayered", nil))
	}
	rendered := EscapeCSS(`@import url("` + url + `") layer(` + layerName + `);`)
	return globalRuleFunc(func() string { return rendered })
}

// Keyframes emits an @keyframes animation rule.
func Keyframes(name string, stops ...KeyframeStop) GlobalRule {
	if err := validatePropName(name); err != nil {
		panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
	}
	if len(stops) == 0 {
		return globalRuleFunc(func() string { return "" })
	}
	var b strings.Builder
	b.WriteString("@keyframes ")
	b.WriteString(name)
	b.WriteByte('{')
	for _, stop := range stops {
		if err := validateSelectorOrQuery(stop.Offset); err != nil {
			panic(errcode.New(errcode.SecRawCSSEscape, err.Error(), err))
		}
		var acc ruleAccumulator
		acc.collect(nil, "", false, stop.Rules)
		if len(acc.baseDecls) == 0 {
			continue
		}
		b.WriteString(stop.Offset)
		b.WriteByte('{')
		writeDecls(&b, acc.baseDecls)
		b.WriteByte('}')
	}
	b.WriteByte('}')
	rendered := EscapeCSS(b.String())
	return globalRuleFunc(func() string { return rendered })
}

// globalLayerRule is a global rule whose CSS belongs inside one @layer block.
// RenderGlobalCSS merges adjacent rules of the same layer into one block.
type globalLayerRule struct {
	layer string
	// body is the raw CSS inside the layer block, not yet escaped.
	body string
}

func (globalLayerRule) globalRule() {}

// RenderGlobalCSS renders a slice of GlobalRule items into a single CSS string.
// Adjacent layered rules that name the same layer share one @layer block.
// Why: merging is limited to neighbours, so the cascade order of the input is
// unchanged; a rule from another layer, or an unlayered rule, closes the block.
func RenderGlobalCSS(rules []GlobalRule) string {
	if len(rules) == 0 {
		return ""
	}
	var b strings.Builder
	open := ""
	closeBlock := func() {
		if open != "" {
			b.WriteByte('}')
			open = ""
		}
	}
	for _, r := range rules {
		switch v := r.(type) {
		case globalLayerRule:
			if v.body == "" {
				continue
			}
			if v.layer != open {
				closeBlock()
				b.WriteString("@layer ")
				b.WriteString(v.layer)
				b.WriteByte('{')
				open = v.layer
			}
			b.WriteString(EscapeCSS(v.body))
		case globalRuleFunc:
			closeBlock()
			b.WriteString(v())
		}
	}
	closeBlock()
	return b.String()
}

type varRuleEntry struct {
	key string
	css string
}

// Sink is a per-request deduplicating CSS collector used during SSR.
// It is not safe for concurrent use across goroutines without external synchronization;
// each SSR request owns its own Sink.
type Sink struct {
	globals  []GlobalRule
	seen     map[string]struct{}
	hashes   []string
	byLayer  map[string][]string
	varSeen  map[string]int
	varRules []varRuleEntry
	// devCSS holds the raw CSS of each accepted hash. Only development builds
	// fill it, to detect class-name collisions; production never allocates it.
	devCSS map[string]string
}

// NewSink creates a new per-request deduplicating CSS Sink.
func NewSink(globals ...GlobalRule) *Sink {
	s := &Sink{
		seen:    make(map[string]struct{}),
		byLayer: make(map[string][]string),
		varSeen: make(map[string]int),
	}
	if len(globals) > 0 {
		s.globals = append(s.globals, globals...)
	}
	return s
}

// AddGlobal appends global CSS rules to the Sink.
func (s *Sink) AddGlobal(rules ...GlobalRule) {
	if s == nil {
		return
	}
	for _, r := range rules {
		if r != nil {
			s.globals = append(s.globals, r)
		}
	}
}

// AddEntries deduplicates and records compiled StyleRuleEntry items by Hash.
// The first rule seen for a hash is kept. In development builds a hash hit whose
// CSS differs from the kept rule is a class-name collision and panics with
// FW-CSS-CLASS-COLLISION; production builds drop the later rule silently.
func (s *Sink) AddEntries(entries []view.StyleRuleEntry) {
	if s == nil || len(entries) == 0 {
		return
	}
	for _, e := range entries {
		if e.Hash == "" || e.CSS == "" {
			continue
		}
		if _, exists := s.seen[e.Hash]; exists {
			// Why: the text comparison runs only on a hash hit, never on the
			// unique path, and only in dev builds (compiled out under production).
			if !isProduction {
				s.checkCollision(e)
			}
			continue
		}
		s.seen[e.Hash] = struct{}{}
		s.hashes = append(s.hashes, e.Hash)
		if !isProduction {
			if s.devCSS == nil {
				s.devCSS = make(map[string]string)
			}
			s.devCSS[e.Hash] = e.CSS
		}
		layer := e.Layer
		if layer == "" {
			layer = LayerBase.String()
		}
		s.byLayer[layer] = append(s.byLayer[layer], EscapeCSS(e.CSS))
	}
}

// checkCollision panics with FW-CSS-CLASS-COLLISION when e reuses the hash of a
// kept rule with different CSS text. Identical text is the normal dedupe and
// returns silently.
func (s *Sink) checkCollision(e view.StyleRuleEntry) {
	kept, ok := s.devCSS[e.Hash]
	if !ok || kept == e.CSS {
		return
	}
	msg := "css class " + e.Hash + " is shared by two different rules: kept \"" +
		collisionExcerpt(kept) + "\", incoming \"" + collisionExcerpt(e.CSS) + "\""
	panic(errcode.New(errcode.CSSClassCollision, msg, nil))
}

// collisionExcerptMax bounds each CSS excerpt in a collision message so a huge
// rule cannot flood the log.
const collisionExcerptMax = 240

// collisionExcerpt returns at most collisionExcerptMax bytes of css, cut on a
// UTF-8 rune boundary and marked with "..." when truncated.
func collisionExcerpt(css string) string {
	if len(css) <= collisionExcerptMax {
		return css
	}
	n := collisionExcerptMax
	for n > 0 && !utf8.RuneStart(css[n]) {
		n--
	}
	return css[:n] + "..."
}

// AddVarRule records an SSR initial custom-property rule `[data-fw="<scopeID>"]{<varName>:<val>}`.
func (s *Sink) AddVarRule(scopeID, varName, val string) {
	if s == nil || scopeID == "" {
		return
	}
	// Why: scopeID is interpolated into [data-fw="<scopeID>"]; validate it against
	// CSS selector, rule, comment, escape, and </style breakouts.
	mustValidScopeID(scopeID)
	mustValidVarName(varName)
	mustValidCSSValue(val)
	key := scopeID + "|" + varName
	rule := EscapeCSS(`[data-fw="` + scopeID + `"]{` + varName + `:` + val + `}`)
	if idx, exists := s.varSeen[key]; exists {
		s.varRules[idx].css = rule
		return
	}
	s.varSeen[key] = len(s.varRules)
	s.varRules = append(s.varRules, varRuleEntry{key: key, css: rule})
}

// Hashes returns a copy of all deduplicated rule hashes collected so far.
func (s *Sink) Hashes() []string {
	if s == nil || len(s.hashes) == 0 {
		return nil
	}
	out := make([]string, len(s.hashes))
	copy(out, s.hashes)
	return out
}

// Render emits the @layer prelude, global CSS rules, deduplicated layered rules
// in canonical cascade order, and SSR custom-property rules.
func (s *Sink) Render() string {
	var b strings.Builder
	b.WriteString(LayerPrelude)
	if s == nil {
		return b.String()
	}
	if len(s.globals) > 0 {
		b.WriteString(RenderGlobalCSS(s.globals))
	}

	layers := s.orderedLayers()
	for _, layer := range layers {
		rules := s.byLayer[layer]
		if len(rules) == 0 {
			continue
		}
		b.WriteString("@layer ")
		b.WriteString(layer)
		b.WriteByte('{')
		for _, r := range rules {
			b.WriteString(r)
		}
		b.WriteByte('}')
	}

	for _, vr := range s.varRules {
		b.WriteString(vr.css)
	}
	return b.String()
}

func (s *Sink) orderedLayers() []string {
	if len(s.byLayer) == 0 {
		return nil
	}
	layers := make([]string, 0, len(s.byLayer))
	for k := range s.byLayer {
		layers = append(layers, k)
	}
	slices.SortFunc(layers, func(a, b string) int {
		ri, pi := layerRank(a)
		rj, pj := layerRank(b)
		if ri != rj {
			return cmp.Compare(ri, rj)
		}
		if pi != pj {
			return cmp.Compare(pi, pj)
		}
		return cmp.Compare(a, b)
	})
	return layers
}

func layerRank(layer string) (int, int) {
	switch {
	case layer == "fw-reset":
		return 0, 0
	case layer == "fw-tokens":
		return 1, 0
	case layer == "fw-base":
		return 2, 0
	case layer == "fw-base-state":
		return 3, 0
	case layer == "fw-when":
		return 4, -1
	case strings.HasPrefix(layer, "fw-when.p"):
		p, ok := parseNonNegIntASCII(layer[len("fw-when.p"):])
		if !ok {
			return 4, 0
		}
		return 4, p
	case layer == "fw-when-state":
		return 5, -1
	case strings.HasPrefix(layer, "fw-when-state.p"):
		p, ok := parseNonNegIntASCII(layer[len("fw-when-state.p"):])
		if !ok {
			return 5, 0
		}
		return 5, p
	case layer == "fw-disabled":
		return 6, 0
	default:
		return 7, 0
	}
}

func parseNonNegIntASCII(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > (1<<30-1)/10 {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}
