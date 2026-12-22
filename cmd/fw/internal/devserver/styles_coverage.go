package devserver

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

const coverageTimeout = 2 * time.Minute

// coverageExpr lists the style rules of the page and the classes its elements
// carry. A rule applies when its media condition holds and an element matches
// it now, which Chrome's usage tracking does not report for rules applied
// before tracking started. A rule is matchable when some element fits its selector once state
// pseudo-classes, pseudo-elements and attribute tests are taken off, so a hover
// or theme rule that only waits for its state is not called dead.
const coverageExpr = `(function(){
  var state = /::?(?:hover|focus-visible|focus-within|focus|active|visited|checked|disabled|enabled|target|before|after|placeholder|selection|marker|backdrop|file-selector-button|-webkit-[a-z-]+|-moz-[a-z-]+)(?![\w-])|\[[^\]]*\]/g;
  function matchable(sel){
    var s = sel.replace(state, "\u0001").replace(/(^|[\s>+~,(])\u0001+/g, "$1*").replace(/\u0001/g, "");
    try { return !!document.querySelector(s); } catch (_) { return true; }
  }
  var rules = [], classes = {};
  function matches(sel){ try { return !!document.querySelector(sel); } catch (_) { return false; } }
  function walk(list, layer, media, live){
    for (var i = 0; i < list.length; i++) {
      var r = list[i];
      if (r.styleSheet) { try { walk(r.styleSheet.cssRules, layer, media, live); } catch (_) {} continue; }
      if (r.selectorText !== undefined) {
        rules.push({ selector: r.selectorText, layer: layer, media: media, text: r.cssText, matchable: matchable(r.selectorText), applies: live && matches(r.selectorText) });
        continue;
      }
      if (!r.cssRules || (window.CSSKeyframesRule && r instanceof CSSKeyframesRule)) continue;
      var l = layer, m = media, on = live;
      if (window.CSSLayerBlockRule && r instanceof CSSLayerBlockRule) l = layer ? layer + "." + r.name : r.name;
      else if (window.CSSMediaRule && r instanceof CSSMediaRule) {
        m = media ? media + " and " + r.media.mediaText : r.media.mediaText;
        on = live && matchMedia(r.media.mediaText).matches;
      }
      walk(r.cssRules, l, m, on);
    }
  }
  Array.prototype.forEach.call(document.styleSheets, function(sheet){
    if (sheet.href && sheet.href.indexOf("/_fw/dev/") >= 0) return;
    try { walk(sheet.cssRules, "", "", true); } catch (_) {}
  });
  document.querySelectorAll("*").forEach(function(e){ e.classList.forEach(function(c){ classes[c] = true; }); });
  return { rules: rules, classes: Object.keys(classes), route: location.pathname + location.search + location.hash };
})()`

// routeSettleExpr gives a route just navigated to time to render.
const routeSettleExpr = `new Promise(function(done){
  requestAnimationFrame(function(){ requestAnimationFrame(function(){ setTimeout(done, 250); }); });
  setTimeout(done, 1500);
})`

type coverageRule struct {
	Selector  string `json:"selector"`
	Layer     string `json:"layer"`
	Media     string `json:"media"`
	Text      string `json:"text"`
	Matchable bool   `json:"matchable"`
	Applies   bool   `json:"applies"`
}

type coverageSnapshot struct {
	Rules   []coverageRule `json:"rules"`
	Classes []string       `json:"classes"`
	Route   string         `json:"route"`
}

// coverageSeen is what the visited routes showed, merged.
type coverageSeen struct {
	rules   []coverageRule
	index   map[string]int
	classes map[string]bool
}

func (s *coverageSeen) add(snap coverageSnapshot) {
	if s.index == nil {
		s.index, s.classes = map[string]int{}, map[string]bool{}
	}
	for _, r := range snap.Rules {
		key := r.Layer + "\x00" + r.Media + "\x00" + r.Text
		if i, ok := s.index[key]; ok {
			s.rules[i].Matchable = s.rules[i].Matchable || r.Matchable
			s.rules[i].Applies = s.rules[i].Applies || r.Applies
			continue
		}
		s.index[key] = len(s.rules)
		s.rules = append(s.rules, r)
	}
	for _, c := range snap.Classes {
		s.classes[c] = true
	}
}

// globalFor returns the global rule behind a page rule.
func (m *styleMap) globalFor(r coverageRule) (devStyle, bool) {
	text := squash(r.Text)
	var named devStyle
	found := false
	for _, g := range m.globals {
		if g.Layer != r.Layer || squash(g.Selector) != squash(r.Selector) || squash(g.Media) != squash(r.Media) {
			continue
		}
		for prop, value := range g.Decls {
			if strings.Contains(text, squash(prop+":"+value)) {
				return g, true
			}
			if !found && strings.Contains(text, squash(prop+":")) {
				named, found = g, true
			}
		}
	}
	return named, found
}

// usedClasses closes the classes the page showed over composition: a style
// composed into a used one, or into a global rule, is used.
func usedClasses(seen *coverageSeen, m *styleMap) map[string]bool {
	used := map[string]bool{}
	var mark func(class string)
	mark = func(class string) {
		if used[class] {
			return
		}
		used[class] = true
		for _, p := range m.classes[class].Parts {
			mark(p)
		}
	}
	for c := range seen.classes {
		mark(c)
	}
	for _, r := range seen.rules {
		for _, c := range classInSelector.FindAllStringSubmatch(r.Selector, -1) {
			mark(c[1])
		}
	}
	for _, g := range m.globals {
		for _, p := range g.Parts {
			mark(p)
		}
	}
	return used
}

// buildCoverage splits the app's styles into used, unused and waiting. applied
// holds the squashed text of the rules Chrome saw the page apply.
func buildCoverage(seen *coverageSeen, applied map[string]bool, m *styleMap) mcpserver.CSSCoverageReport {
	report := mcpserver.CSSCoverageReport{Routes: []string{}, Unused: []mcpserver.CSSUnusedRule{}}
	used := usedClasses(seen, m)
	for _, class := range slices.Sorted(maps.Keys(m.classes)) {
		e := m.classes[class]
		// A class with no location is the framework's own or a merge of others.
		if e.File == "" {
			continue
		}
		report.Total++
		if used[class] {
			continue
		}
		source, name := m.location(e)
		report.Unused = append(report.Unused, mcpserver.CSSUnusedRule{
			Kind: "class", Class: class, Selector: "." + class, Layer: e.Layer, Name: name, Source: source, Declarations: e.Decls,
		})
	}
	for _, r := range seen.rules {
		// Rules of hashed classes are counted above, and a binding rule belongs to one element.
		if len(m.classesIn(r.Selector)) > 0 || strings.HasPrefix(r.Selector, "[data-fw=") {
			continue
		}
		report.Total++
		if r.Applies || applied[squash(r.Text)] {
			continue
		}
		g, mapped := m.globalFor(r)
		entry := mcpserver.CSSUnusedRule{Kind: "global", Selector: r.Selector, Layer: r.Layer, Media: r.Media}
		if mapped {
			entry.Source, entry.Name = m.location(g)
			entry.Declarations = g.Decls
		}
		switch {
		case r.Matchable:
			if mapped {
				report.NeverApplied = append(report.NeverApplied, entry)
			}
		case mapped:
			report.Unused = append(report.Unused, entry)
		default:
			report.Unmapped = append(report.Unmapped, r.Selector)
		}
	}
	slices.SortStableFunc(report.Unused, func(a, b mcpserver.CSSUnusedRule) int { return strings.Compare(a.Source, b.Source) })
	report.Used = report.Total - len(report.Unused) - len(report.NeverApplied) - len(report.Unmapped)
	return report
}

// appliedRules returns the squashed text of every rule in the usage ranges.
func appliedRules(ctx context.Context, s *cdp.Session, usage []cdp.RuleUsage) map[string]bool {
	applied := map[string]bool{}
	sheets := map[string][]uint16{}
	for _, u := range usage {
		if !u.Used {
			continue
		}
		text, ok := sheets[u.StyleSheetID]
		if !ok {
			// A sheet that left the page has no text; its rules are then judged by the page alone.
			if raw, err := s.StyleSheetText(ctx, u.StyleSheetID); err == nil {
				text = utf16.Encode([]rune(raw))
			}
			sheets[u.StyleSheetID] = text
		}
		start, end := int(u.StartOffset), int(u.EndOffset)
		if start >= 0 && end > start && end <= len(text) {
			applied[squash(string(utf16.Decode(text[start:end])))] = true
		}
	}
	return applied
}

// CSSCoverage implements mcpserver.AgentStylesHub. It needs a managed browser.
func (h *AgentHub) CSSCoverage(ctx context.Context, sessionID string, req mcpserver.CSSCoverageRequest) (mcpserver.CSSCoverageReport, error) {
	h.awaitSessionGap(ctx, sessionID)
	var none mcpserver.CSSCoverageReport
	mb, err := h.managedFor(sessionID)
	if err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeout(ctx, coverageTimeout)
	defer cancel()
	s, detach, err := cssSession(ctx, mb.page)
	if err != nil {
		return none, err
	}
	defer detach()
	if err := s.StartRuleUsage(ctx); err != nil {
		return none, newBrowserError(codeStyles, "this browser could not track CSS rule usage", err)
	}

	var seen coverageSeen
	var routes, notes []string
	collect := func() (string, error) {
		var snap coverageSnapshot
		if err := evalInto(ctx, s, coverageExpr, &snap); err != nil {
			return "", err
		}
		seen.add(snap)
		return snap.Route, nil
	}
	navigate := func(ctx context.Context, route string) error {
		res, err := h.Drive(ctx, mb.sessionID, []mcpserver.DriveAction{{Type: "navigate", URL: route}})
		if err != nil {
			return err
		}
		if !res.Passed {
			return errors.New("navigation failed")
		}
		ev, err := s.Evaluate(ctx, routeSettleExpr, true)
		if err == nil && ev.Exception != "" {
			err = errors.New(ev.Exception)
		}
		return err
	}
	start, err := collect()
	if err != nil {
		return none, err
	}
	for _, route := range req.Routes {
		if err := navigate(ctx, route); err != nil {
			return none, newBrowserError(codeStyles, "could not visit "+route, err)
		}
		at, err := collect()
		if err != nil {
			return none, err
		}
		routes = append(routes, at)
	}
	if len(req.Routes) == 0 {
		routes = []string{start}
	} else if routes[len(routes)-1] != start {
		if err := navigate(context.WithoutCancel(ctx), start); err != nil {
			notes = append(notes, "could not return to "+start)
		}
	}

	usage, err := s.StopRuleUsage(ctx)
	if err != nil {
		return none, newBrowserError(codeStyles, "could not read CSS rule usage", err)
	}
	entries, mapped, err := styleSources(ctx, s)
	if err != nil {
		return none, err
	}
	report := buildCoverage(&seen, appliedRules(ctx, s, usage), newStyleMap(entries, h.projectDir))
	report.SessionID, report.Routes = mb.sessionID, routes
	report.Notes = append(report.Notes, notes...)
	if !mapped {
		report.Notes = append(report.Notes, noClassMapNote+"; unused css.Style values cannot be listed without it")
	}
	return report, nil
}
