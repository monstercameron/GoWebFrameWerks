package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

const (
	stylesTimeout      = 60 * time.Second
	stylesObjectGroup  = "fw-styles"
	codeStyles         = "FW-MCP-STYLES"
	maxStyleProperties = 60
)

var _ mcpserver.AgentStylesHub = (*AgentHub)(nil)

// stylesElementFn describes the element, its ancestors and the media state.
const stylesElementFn = `function(){
  ` + jsDescribe + `
  var up = [];
  for (var n = this.parentElement; n; n = n.parentElement) up.push(describe(n));
  return { element: describe(this), ancestors: up, route: location.pathname + location.search + location.hash,
    colorScheme: matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light" };
}`

// stylesSettleFn resolves when the element's transitions have finished, so
// computed values are the final ones; an endless animation is cut off.
const stylesSettleFn = `function(){
  var running = this.getAnimations ? this.getAnimations() : [];
  return Promise.race([
    Promise.all(running.map(function(a){ return a.finished.catch(function(){}); })),
    new Promise(function(done){ setTimeout(done, 1000); })
  ]).then(function(){ return true; });
}`

// stylesComputedFn reads computed values getComputedStyleForNode does not
// list, which are those of shorthands.
const stylesComputedFn = `function(names){
  var s = getComputedStyle(this), out = {};
  names.forEach(function(n){ out[n] = s.getPropertyValue(n).trim(); });
  return out;
}`

type stylesElement struct {
	Element     string   `json:"element"`
	Ancestors   []string `json:"ancestors"`
	Route       string   `json:"route"`
	ColorScheme string   `json:"colorScheme"`
}

// cssSession attaches a protocol session of its own with the CSS domain on, so
// forced states end with it and the telemetry session stays as it is.
func cssSession(ctx context.Context, page *cdp.Session) (*cdp.Session, func(), error) {
	var target struct {
		TargetInfo cdp.TargetInfo `json:"targetInfo"`
	}
	if err := page.Call(ctx, "Target.getTargetInfo", nil, &target); err != nil {
		return nil, nil, err
	}
	s, err := page.Client().Attach(ctx, target.TargetInfo.TargetID)
	if err != nil {
		return nil, nil, err
	}
	detach := func() {
		// The session also ends with the browser, so a failed detach leaks nothing.
		_ = s.Client().Browser().Call(context.WithoutCancel(ctx), "Target.detachFromTarget", map[string]any{"sessionId": s.ID()}, nil)
	}
	if err := s.EnableCSS(ctx); err != nil {
		detach()
		return nil, nil, err
	}
	return s, detach, nil
}

// styleSources reads the page's class map; ok is false without -tags fwdev.
func styleSources(ctx context.Context, page *cdp.Session) (entries []devStyle, ok bool, err error) {
	ev, err := page.Evaluate(ctx, styleSourcesExpr, false)
	if err != nil {
		return nil, false, err
	}
	if ev.Exception != "" {
		return nil, false, errors.New(ev.Exception)
	}
	if len(ev.Value) == 0 || string(ev.Value) == "null" {
		return nil, false, nil
	}
	return entries, true, json.Unmarshal(ev.Value, &entries)
}

func callInto(ctx context.Context, s *cdp.Session, objectID, declaration string, out any, args ...any) error {
	res, err := s.CallFunctionOn(ctx, objectID, declaration, true, args...)
	if err != nil {
		return err
	}
	if res.Exception != "" {
		return errors.New(res.Exception)
	}
	if out == nil || len(res.Value) == 0 {
		return nil
	}
	return json.Unmarshal(res.Value, out)
}

// Styles implements mcpserver.AgentStylesHub. It needs a managed browser.
func (h *AgentHub) Styles(ctx context.Context, sessionID string, req mcpserver.StylesRequest) (mcpserver.StylesReport, error) {
	var none mcpserver.StylesReport
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeout(ctx, stylesTimeout)
	defer cancel()
	// A forced state must not interleave with fw_drive's pointer and keys.
	mb.inputMu.Lock()
	defer mb.inputMu.Unlock()

	s, detach, err := cssSession(ctx, mb.page)
	if err != nil {
		return none, err
	}
	defer detach()

	selector := req.Selector
	if req.OwnerID != 0 {
		selector = `[data-fw-owner="` + strconv.FormatUint(req.OwnerID, 10) + `"]`
	}
	obj, err := s.EvaluateObject(ctx, targetExpr(req.Ref, selector), stylesObjectGroup)
	if err != nil {
		return none, err
	}
	if obj.Exception != "" || obj.Subtype != "node" || obj.ObjectID == "" {
		what := selector
		if req.Ref != "" {
			what = "ref:" + req.Ref
		}
		return none, newBrowserError("FW-MCP-INVALID-PARAMS", "no element matches "+strconv.Quote(what)+"; take a new fw_snapshot", nil)
	}
	node, err := s.RequestNode(ctx, obj.ObjectID)
	if err != nil {
		return none, err
	}

	var before map[string]string
	if len(req.Pseudo) > 0 {
		if before, err = s.ComputedStyle(ctx, node); err != nil {
			return none, err
		}
		if err := s.ForcePseudoState(ctx, node, req.Pseudo); err != nil {
			return none, newBrowserError(codeStyles, "this browser could not force "+strings.Join(req.Pseudo, ", "), err)
		}
		if err := callInto(ctx, s, obj.ObjectID, stylesSettleFn, nil); err != nil {
			return none, err
		}
	}
	matched, err := s.MatchedStyles(ctx, node)
	if err != nil {
		return none, err
	}
	computed, err := s.ComputedStyle(ctx, node)
	if err != nil {
		return none, err
	}
	var el stylesElement
	if err := callInto(ctx, s, obj.ObjectID, stylesElementFn, &el); err != nil {
		return none, err
	}
	entries, mapped, err := styleSources(ctx, s)
	if err != nil {
		return none, err
	}

	c := newCascade(matched)
	props := slices.Clone(req.Properties)
	if len(props) == 0 {
		props = c.declaredProps()
	}
	var missing []string
	for _, p := range props {
		if _, ok := computed[p]; !ok {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		var values map[string]string
		if err := callInto(ctx, s, obj.ObjectID, stylesComputedFn, &values, missing); err != nil {
			return none, err
		}
		maps.Copy(computed, values)
	}

	report := buildStylesReport(c, newStyleMap(entries, h.projectDir), props, len(req.Properties) > 0, computed, el)
	report.SessionID, report.Forced = mb.sessionID, req.Pseudo
	for i := range report.Properties {
		p := &report.Properties[i]
		if old, ok := before[p.Property]; ok && old != p.Computed {
			p.Unforced = old
		}
	}
	if !mapped {
		report.Notes = append(report.Notes, noClassMapNote)
	}
	return report, nil
}

// declaredProps returns the properties the element's own author rules and
// style attribute set, as written.
func (c *cascade) declaredProps() []string {
	var out []string
	for _, r := range c.rules {
		if r.level != 0 || r.origin == originUA {
			continue
		}
		for _, d := range r.decls {
			if !strings.HasPrefix(d.name, "--") && !slices.Contains(out, d.name) {
				out = append(out, d.name)
			}
		}
	}
	slices.Sort(out)
	return out[:min(len(out), maxStyleProperties)]
}

// buildStylesReport answers each property from the cascade and lists the rules
// behind the answers. With filtered set, rules list only the declarations that
// bear on the properties.
func buildStylesReport(c *cascade, m *styleMap, props []string, filtered bool, computed map[string]string, el stylesElement) mcpserver.StylesReport {
	report := mcpserver.StylesReport{
		Element: el.Element, Route: el.Route, ColorScheme: el.ColorScheme,
		Properties: []mcpserver.StyleProperty{}, Rules: []mcpserver.StyleRule{},
	}
	element := func(level int) string {
		if level > 0 && level <= len(el.Ancestors) {
			return el.Ancestors[level-1]
		}
		return ""
	}

	// Which rules to list: the element's own author rules, and any rule that
	// gives a property or variable its value.
	include := map[int]bool{}
	for i, r := range c.rules {
		if r.level == 0 && r.origin != originUA {
			include[i] = true
		}
	}
	type answer struct {
		w     winner
		level int
		found bool
		vars  []varUse
	}
	answers := make([]answer, len(props))
	wanted := map[string]bool{}
	// used holds the custom property declarations a value resolved through.
	used := map[winner]bool{}
	for i, prop := range props {
		wanted[prop] = true
		a := &answers[i]
		a.w, a.level, a.found = c.lookup(prop, 0)
		if !a.found {
			continue
		}
		include[a.w.rule] = true
		a.vars = c.vars(c.rules[a.w.rule].decls[a.w.decl].longs[prop], a.level)
		for _, v := range a.vars {
			wanted[v.name] = true
			if v.found {
				include[v.w.rule] = true
				used[v.w] = true
			}
		}
	}

	// A rule that lost a listed value is listed too, such as the light token a
	// dark one replaced.
	for name := range wanted {
		_, level, ok := c.lookup(name, 0)
		for i, r := range c.rules {
			if ok && r.level == level && r.origin != originUA &&
				slices.ContainsFunc(r.decls, func(d cascadeDecl) bool { _, has := d.longs[name]; return has }) {
				include[i] = true
			}
		}
	}

	// Rules are numbered highest precedence first, the element's before inherited ones.
	order := make([]int, 0, len(include))
	for i := range include {
		order = append(order, i)
	}
	slices.SortFunc(order, func(a, b int) int {
		if d := c.rules[a].level - c.rules[b].level; d != 0 {
			return d
		}
		return c.rules[b].order - c.rules[a].order
	})
	ids := make(map[int]int, len(order))
	for n, i := range order {
		ids[i] = n + 1
	}

	for _, i := range order {
		r := &c.rules[i]
		rule := mcpserver.StyleRule{
			ID: ids[i], Selector: r.selector, Layer: r.layer, Media: r.media, Origin: r.origin,
			Classes: m.classesIn(r.selector), InheritedFrom: element(r.level), Declarations: []mcpserver.StyleDeclaration{},
		}
		for di := range r.decls {
			d := &r.decls[di]
			// relevant are the properties of this declaration the report is about.
			var relevant []string
			for long := range d.longs {
				if wanted[long] {
					relevant = append(relevant, long)
				}
			}
			slices.Sort(relevant)
			if len(relevant) == 0 {
				if filtered || r.level > 0 {
					continue
				}
				relevant = []string{d.name}
			}
			if r.level > 0 && !slices.ContainsFunc(relevant, inheritedProp) {
				continue
			}
			decl := mcpserver.StyleDeclaration{Property: d.name, Value: d.value, Important: d.important, Status: "overridden"}
			for _, long := range relevant {
				w, _, ok := c.lookup(long, 0)
				if (ok && w == winner{i, di}) || used[winner{i, di}] {
					decl.Status, decl.OverriddenBy = "won", 0
					break
				}
				if ok && decl.OverriddenBy == 0 {
					decl.OverriddenBy = ids[w.rule]
				}
			}
			source, name := m.declSource(r, d)
			if rule.Source == "" {
				rule.Source, rule.Name = source, name
			} else if source != rule.Source {
				decl.Source = source
			}
			rule.Declarations = append(rule.Declarations, decl)
		}
		if rule.Source == "" && len(rule.Classes) > 0 {
			rule.Source, rule.Name = rule.Classes[0].Source, rule.Classes[0].Name
		}
		report.Rules = append(report.Rules, rule)
	}

	for i, prop := range props {
		a := &answers[i]
		p := mcpserver.StyleProperty{Property: prop, Computed: computed[prop]}
		if a.found {
			r := &c.rules[a.w.rule]
			d := &r.decls[a.w.decl]
			p.Rule, p.Value, p.Selector, p.Layer = ids[a.w.rule], d.longs[prop], r.selector, r.layer
			p.Source, p.Name = m.declSource(r, d)
			p.InheritedFrom = element(a.level)
			for _, other := range order {
				if other != a.w.rule && c.rules[other].level == a.level &&
					slices.ContainsFunc(c.rules[other].decls, func(o cascadeDecl) bool { _, ok := o.longs[prop]; return ok }) {
					p.Overrode = append(p.Overrode, ids[other])
				}
			}
			for _, v := range a.vars {
				use := mcpserver.StyleVar{Name: v.name, Value: computed[v.name]}
				if v.found {
					vr := &c.rules[v.w.rule]
					vd := &vr.decls[v.w.decl]
					use.Value, use.Rule, use.Layer = vd.value, ids[v.w.rule], vr.layer
					use.Media, use.Element = strings.Join(vr.media, " and "), element(v.level)
					use.Source, _ = m.declSource(vr, vd)
				}
				p.Vars = append(p.Vars, use)
			}
		}
		report.Properties = append(report.Properties, p)
	}
	return report
}
