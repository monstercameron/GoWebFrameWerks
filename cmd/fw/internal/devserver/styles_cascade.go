package devserver

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// This file is the pure cascade: from Chrome's matched rules to which
// declaration wins each longhand, on the element and on its ancestors.

const (
	originAuthor = "author"
	originInline = "inline"
	originUA     = "user-agent"
	// maxVarDepth bounds how far a chain of var() references is followed.
	maxVarDepth = 8
)

// shorthandLonghands names the longhands of the common shorthands. Chrome does
// not expand a shorthand whose value holds var(), so the cascade needs them.
var shorthandLonghands = func() map[string][]string {
	sides := func(prefix, suffix string) []string {
		return []string{prefix + "-top" + suffix, prefix + "-right" + suffix, prefix + "-bottom" + suffix, prefix + "-left" + suffix}
	}
	m := map[string][]string{
		"background":      {"background-color", "background-image", "background-position-x", "background-position-y", "background-size", "background-repeat", "background-attachment", "background-origin", "background-clip"},
		"margin":          sides("margin", ""),
		"padding":         sides("padding", ""),
		"inset":           {"top", "right", "bottom", "left"},
		"border-width":    sides("border", "-width"),
		"border-style":    sides("border", "-style"),
		"border-color":    sides("border", "-color"),
		"border-radius":   {"border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius"},
		"outline":         {"outline-color", "outline-style", "outline-width"},
		"font":            {"font-style", "font-variant", "font-weight", "font-stretch", "font-size", "line-height", "font-family"},
		"flex":            {"flex-grow", "flex-shrink", "flex-basis"},
		"flex-flow":       {"flex-direction", "flex-wrap"},
		"gap":             {"row-gap", "column-gap"},
		"overflow":        {"overflow-x", "overflow-y"},
		"place-content":   {"align-content", "justify-content"},
		"place-items":     {"align-items", "justify-items"},
		"place-self":      {"align-self", "justify-self"},
		"text-decoration": {"text-decoration-line", "text-decoration-style", "text-decoration-color", "text-decoration-thickness"},
		"list-style":      {"list-style-type", "list-style-position", "list-style-image"},
		"transition":      {"transition-property", "transition-duration", "transition-timing-function", "transition-delay", "transition-behavior"},
		"animation":       {"animation-name", "animation-duration", "animation-timing-function", "animation-delay", "animation-iteration-count", "animation-direction", "animation-fill-mode", "animation-play-state"},
	}
	for _, side := range []string{"top", "right", "bottom", "left"} {
		p := "border-" + side
		m[p] = []string{p + "-width", p + "-style", p + "-color"}
	}
	m["border"] = slices.Concat(m["border-width"], m["border-style"], m["border-color"])
	return m
}()

// inheritedProps are the properties a child takes from its parent when no rule
// sets them; custom properties are inherited too.
var inheritedProps = map[string]bool{
	"border-collapse": true, "border-spacing": true, "caret-color": true, "color": true, "color-scheme": true,
	"cursor": true, "direction": true, "fill": true, "font": true, "font-family": true, "font-feature-settings": true,
	"font-size": true, "font-stretch": true, "font-style": true, "font-variant": true, "font-weight": true,
	"letter-spacing": true, "line-height": true, "list-style": true, "list-style-image": true,
	"list-style-position": true, "list-style-type": true, "overflow-wrap": true, "pointer-events": true,
	"quotes": true, "stroke": true, "tab-size": true, "text-align": true, "text-indent": true,
	"text-shadow": true, "text-transform": true, "visibility": true, "white-space": true, "word-break": true,
	"word-spacing": true, "writing-mode": true,
}

func inheritedProp(name string) bool {
	return strings.HasPrefix(name, "--") || inheritedProps[name]
}

var varRef = regexp.MustCompile(`var\(\s*(--[^\s,)]+)`)

// cascadeDecl is one declaration as written, with the longhands it sets.
type cascadeDecl struct {
	name      string
	value     string
	important bool
	// longs maps each property the declaration sets, its own name included, to the value it sets.
	longs map[string]string
}

// cascadeRule is one rule that matched the element (level 0) or an ancestor.
type cascadeRule struct {
	level int
	// order is the position in Chrome's list, which runs from lowest to highest precedence.
	order    int
	selector string
	layer    string
	media    []string
	origin   string
	decls    []cascadeDecl
}

// winner points at one declaration.
type winner struct {
	rule, decl int
}

type cascade struct {
	rules   []cascadeRule
	levels  int
	winners []map[string]winner
}

// newCascade flattens the matched styles and finds each level's winners.
func newCascade(m cdp.MatchedStyles) *cascade {
	c := &cascade{levels: 1 + len(m.Inherited)}
	c.addLevel(0, m.MatchedCSSRules, m.InlineStyle)
	for i := range m.Inherited {
		c.addLevel(i+1, m.Inherited[i].MatchedCSSRules, m.Inherited[i].InlineStyle)
	}
	c.winners = make([]map[string]winner, c.levels)
	for level := range c.winners {
		c.winners[level] = c.levelWinners(level)
	}
	return c
}

func (c *cascade) addLevel(level int, matches []cdp.CSSRuleMatch, inline *cdp.CSSStyle) {
	order := 0
	for i := range matches {
		r := &matches[i].Rule
		rule := cascadeRule{level: level, order: order, selector: r.SelectorList.Text, origin: originAuthor, decls: cascadeDecls(r.Style)}
		if r.Origin == "user-agent" {
			rule.origin = originUA
		}
		var layers []string
		for j := len(r.Layers) - 1; j >= 0; j-- {
			layers = append(layers, r.Layers[j].Text)
		}
		rule.layer = strings.Join(layers, ".")
		for j := len(r.Media) - 1; j >= 0; j-- {
			rule.media = append(rule.media, r.Media[j].Text)
		}
		c.rules = append(c.rules, rule)
		order++
	}
	if inline != nil {
		if decls := cascadeDecls(*inline); len(decls) > 0 {
			c.rules = append(c.rules, cascadeRule{level: level, order: order, selector: "style attribute", origin: originInline, decls: decls})
		}
	}
}

// cascadeDecls returns the declarations of a block. Chrome lists what was
// written, marked by a source range, and then the longhands it expanded; the
// browser's own rules carry no ranges, so there every entry counts.
func cascadeDecls(style cdp.CSSStyle) []cascadeDecl {
	written := slices.ContainsFunc(style.CSSProperties, func(p cdp.CSSProperty) bool { return p.Range != nil })
	var out []cascadeDecl
	for _, p := range style.CSSProperties {
		if (written && p.Range == nil) || p.Disabled || (p.ParsedOk != nil && !*p.ParsedOk) {
			continue
		}
		value, important := strings.CutSuffix(strings.TrimSpace(p.Value), "!important")
		d := cascadeDecl{name: p.Name, value: strings.TrimSpace(value), important: important || p.Important}
		d.longs = map[string]string{p.Name: d.value}
		for _, long := range shorthandLonghands[p.Name] {
			d.longs[long] = d.value
		}
		for _, long := range p.LonghandProperties {
			v, _ := strings.CutSuffix(long.Value, "!important")
			if v = strings.TrimSpace(v); v == "" {
				v = d.value
			}
			d.longs[long.Name] = v
		}
		out = append(out, d)
	}
	return out
}

// layerRanks orders the layers of one level. Chrome lists rules from the lowest
// layer up, so the first appearance of each layer gives its rank; unlayered
// rules rank above every layer.
func (c *cascade) layerRanks(level int) map[string]int {
	ranks := map[string]int{}
	for _, r := range c.rules {
		if r.level == level && r.origin == originAuthor && r.layer != "" {
			if _, ok := ranks[r.layer]; !ok {
				ranks[r.layer] = len(ranks)
			}
		}
	}
	ranks[""] = len(ranks)
	return ranks
}

// band ranks a declaration by origin and importance, higher winning.
func band(origin string, important bool) int {
	switch {
	case origin == originUA && important:
		return 5
	case origin == originInline && important:
		return 4
	case origin == originAuthor && important:
		return 3
	case origin == originInline:
		return 2
	case origin == originAuthor:
		return 1
	}
	return 0
}

func (c *cascade) levelWinners(level int) map[string]winner {
	ranks := c.layerRanks(level)
	out := map[string]winner{}
	compare := func(a, b winner) int {
		ra, rb := &c.rules[a.rule], &c.rules[b.rule]
		da, db := &ra.decls[a.decl], &rb.decls[b.decl]
		if n := cmp.Compare(band(ra.origin, da.important), band(rb.origin, db.important)); n != 0 {
			return n
		}
		// Important declarations reverse the layer order: the lowest layer wins.
		if da.important && ra.origin == originAuthor {
			if n := cmp.Compare(ranks[rb.layer], ranks[ra.layer]); n != 0 {
				return n
			}
		}
		return cmp.Or(cmp.Compare(ra.order, rb.order), cmp.Compare(a.decl, b.decl))
	}
	for ri := range c.rules {
		if c.rules[ri].level != level {
			continue
		}
		for di := range c.rules[ri].decls {
			w := winner{ri, di}
			for long := range c.rules[ri].decls[di].longs {
				if best, ok := out[long]; !ok || compare(w, best) > 0 {
					out[long] = w
				}
			}
		}
	}
	return out
}

// lookup returns the declaration that gives prop its value for the element at
// level, following inheritance upwards, and the level it was found at.
func (c *cascade) lookup(prop string, level int) (winner, int, bool) {
	for l := level; l < c.levels; l++ {
		w, ok := c.winners[l][prop]
		if !ok {
			if !inheritedProp(prop) {
				break
			}
			continue
		}
		if c.rules[w.rule].decls[w.decl].longs[prop] == "inherit" && l+1 < c.levels {
			continue
		}
		return w, l, true
	}
	return winner{}, 0, false
}

// varUse is one custom property a value resolved through.
type varUse struct {
	name  string
	found bool
	w     winner
	level int
}

// vars returns the custom properties value resolves through, outermost first.
func (c *cascade) vars(value string, level int) []varUse {
	var out []varUse
	seen := map[string]bool{}
	var walk func(value string, level, depth int)
	walk = func(value string, level, depth int) {
		if depth >= maxVarDepth {
			return
		}
		for _, m := range varRef.FindAllStringSubmatch(value, -1) {
			name := m[1]
			if seen[name] {
				continue
			}
			seen[name] = true
			w, at, ok := c.lookup(name, level)
			out = append(out, varUse{name: name, found: ok, w: w, level: at})
			if ok {
				walk(c.rules[w.rule].decls[w.decl].value, at, depth+1)
			}
		}
	}
	walk(value, level, 0)
	return out
}
