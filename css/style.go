package css

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// ruleItemMarker embeds a concrete view.Item so uncompiled Rule values
// (declRule, multiDeclRule, variantRule) satisfy view.Item / view.StyleItem
// directly without satisfying view.Node or matching view.ExternalClassItem.
type ruleItemMarker struct {
	view.ExternalClassItem
}

type declRule struct {
	ruleItemMarker
	prop string
	val  string
}

func (declRule) cssRule() {}

func (r declRule) StyleClassName() string {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.ClassName
}

func (r declRule) StyleEntries() []view.StyleRuleEntry {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.Entries
}

type multiDeclRule struct {
	ruleItemMarker
	decls          []declRule
	keepDuplicates bool
}

func (multiDeclRule) cssRule() {}

func (r multiDeclRule) StyleClassName() string {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.ClassName
}

func (r multiDeclRule) StyleEntries() []view.StyleRuleEntry {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.Entries
}

type variantRule struct {
	ruleItemMarker
	suffix   string
	atRule   string
	disabled bool
	rules    []Rule
}

func (variantRule) cssRule() {}

func (r variantRule) StyleClassName() string {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.ClassName
}

func (r variantRule) StyleEntries() []view.StyleRuleEntry {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{r}).StaticStyle.Entries
}

type compiledVariant struct {
	atRules  []string
	suffix   string
	disabled bool
	decls    []declRule
}

type sheet struct {
	view.StaticStyle
	baseDecls []declRule
	variants  []compiledVariant
}

func (*sheet) cssRule() {}

// ClassName returns the deterministic hashed class name for this sheet.
func (s *sheet) ClassName() string { return s.StaticStyle.ClassName }

// Style compiles one or more Rules (declarations, variants, or nested Sheets)
// into an immutable Sheet with a deterministic 64-bit FNV-1a class name.
// Static declarations merge last-write-wins into @layer fw-base, pseudo-state
// and media/container variants route to @layer fw-base-state, and Disabled
// variants route to @layer fw-disabled.
func Style(rules ...Rule) Sheet {
	return compileSheet(LayerBase, LayerBaseState, LayerDisabled, rules)
}

// MergeSheets merges multiple static view.StyleItem values on one element
// last-write-wins into a single deterministic class and rule entry list.
func MergeSheets(sheets ...view.StyleItem) (string, []view.StyleRuleEntry) {
	var nonNil []view.StyleItem
	for _, item := range sheets {
		if item != nil {
			nonNil = append(nonNil, item)
		}
	}
	if len(nonNil) == 0 {
		return "", nil
	}
	if len(nonNil) == 1 {
		switch s := nonNil[0].(type) {
		case declRule:
			compiled := compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{s})
			return compiled.StaticStyle.ClassName, compiled.StaticStyle.Entries
		case multiDeclRule:
			compiled := compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{s})
			return compiled.StaticStyle.ClassName, compiled.StaticStyle.Entries
		case variantRule:
			compiled := compileSheet(LayerBase, LayerBaseState, LayerDisabled, []Rule{s})
			return compiled.StaticStyle.ClassName, compiled.StaticStyle.Entries
		}
		return nonNil[0].StyleClassName(), nonNil[0].StyleEntries()
	}

	var acc ruleAccumulator
	for _, item := range nonNil {
		switch s := item.(type) {
		case *sheet:
			acc.addDecls(s.baseDecls)
			for _, v := range s.variants {
				acc.addVariant(v.atRules, v.suffix, v.disabled, v.decls)
			}
		case declRule:
			acc.addDecl(s)
		case multiDeclRule:
			acc.addDecls(s.decls)
		case variantRule:
			acc.collect(nil, "", false, []Rule{s})
		default:
			cls := item.StyleClassName()
			for _, e := range item.StyleEntries() {
				atRules, suffix, disabled, decls, ok := parseStyleRuleEntry(cls, e)
				if !ok {
					continue
				}
				isStateLayer := e.Layer == LayerBaseState.String() || e.Layer == LayerWhenState.String()
				if disabled || isStateLayer || len(atRules) > 0 || suffix != "" {
					acc.addVariant(atRules, suffix, disabled, decls)
				} else {
					acc.addDecls(decls)
				}
			}
		}
	}
	merged := finalizeSheet(LayerBase, LayerBaseState, LayerDisabled, &acc)
	if devhook.Enabled && !devhook.HasStyleParts(merged.StaticStyle.ClassName) {
		parts := make([]string, 0, len(nonNil))
		for _, item := range nonNil {
			parts = append(parts, item.StyleClassName())
		}
		recordClass(LayerBase, merged, parts)
	}
	return merged.StaticStyle.ClassName, merged.StaticStyle.Entries
}
