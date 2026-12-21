package css

import (
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// The functions here fill the dev class map that fw_styles and fw_css_coverage
// read. Every call is behind devhook.Enabled, a false constant without the
// fwdev tag, so none of this reaches a production build.

// recordClass records the class of s, composed of the classes in parts.
func recordClass(layer Layer, s *sheet, parts []string) {
	class := s.StaticStyle.ClassName
	// Merging a sheet with one that already contains it yields that same class.
	parts = slices.DeleteFunc(parts, func(p string) bool { return p == class })
	if devhook.HasStyle(class) && (len(parts) == 0 || devhook.HasStyleParts(class)) {
		return
	}
	decls := make(map[string]string, len(s.baseDecls))
	for _, v := range s.variants {
		for _, d := range v.decls {
			decls[d.prop] = d.val
		}
	}
	for _, d := range s.baseDecls {
		decls[d.prop] = d.val
	}
	devhook.RecordStyle(devhook.StyleMeta{Class: class, Layer: layer.String(), Decls: decls, Parts: parts})
}

// sheetParts appends the class names of the sheets composed into rules.
func sheetParts(parts []string, rules []Rule) []string {
	for _, r := range rules {
		switch v := r.(type) {
		case *sheet:
			parts = append(parts, v.StaticStyle.ClassName)
		case variantRule:
			parts = sheetParts(parts, v.rules)
		}
	}
	return parts
}

// recordGlobal records the rules a Global or GlobalMedia call emits.
func recordGlobal(layer, query, selector string, acc *ruleAccumulator, parts []string) {
	record := func(media, sel string, decls []declRule) {
		if len(decls) == 0 {
			return
		}
		m := make(map[string]string, len(decls))
		for _, d := range decls {
			m[d.prop] = d.val
		}
		devhook.RecordStyle(devhook.StyleMeta{Layer: layer, Media: media, Selector: sel, Decls: m, Parts: parts})
	}
	record(query, selector, acc.baseDecls)
	for _, v := range acc.variants {
		media := []string{}
		if query != "" {
			media = append(media, query)
		}
		for _, at := range v.atRules {
			media = append(media, strings.TrimPrefix(at, "@media "))
		}
		record(strings.Join(media, " and "), ":is("+selector+")"+v.suffix, v.decls)
	}
}

// recordTokens records custom properties declared on selector in the token layer.
func recordTokens(selector string, vars []VarDecl) {
	if len(vars) == 0 {
		return
	}
	m := make(map[string]string, len(vars))
	for _, v := range vars {
		m[v.Name] = v.Value
	}
	devhook.RecordStyle(devhook.StyleMeta{Layer: LayerTokens.String(), Selector: selector, Decls: m})
}
