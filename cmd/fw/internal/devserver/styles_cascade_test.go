package devserver

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
)

// matchedFixture is CSS.getMatchedStylesForNode as Chrome shapes it: rules from
// the lowest precedence up, written declarations marked by a range, shorthands
// with var() left without longhand values.
const matchedFixture = `{
  "inlineStyle": {"cssProperties": [{"name": "margin", "value": "1px", "range": {}}]},
  "matchedCSSRules": [
    {"rule": {"selectorList": {"text": "button"}, "origin": "user-agent", "style": {"cssProperties": [{"name": "color", "value": "buttontext"}, {"name": "cursor", "value": "default"}]}}},
    {"rule": {"selectorList": {"text": ".a"}, "origin": "regular", "layers": [{"text": "fw-base"}], "style": {"cssProperties": [
      {"name": "background", "value": "var(--bg, red)", "range": {}},
      {"name": "color", "value": "red !important", "important": true, "range": {}},
      {"name": "background-color", "value": ""},
      {"name": "width", "value": "bad", "range": {}, "parsedOk": false}]}}},
    {"rule": {"selectorList": {"text": ".a"}, "origin": "regular", "layers": [{"text": "fw-disabled"}], "style": {"cssProperties": [
      {"name": "color", "value": "pink !important", "important": true, "range": {}},
      {"name": "padding", "value": "2px", "range": {}, "longhandProperties": [{"name": "padding-top", "value": "2px"}]}]}}}
  ],
  "inherited": [
    {"matchedCSSRules": [{"rule": {"selectorList": {"text": "div"}, "origin": "regular", "style": {"cssProperties": [{"name": "font-size", "value": "20px", "range": {}}, {"name": "width", "value": "1px", "range": {}}]}}}]},
    {"matchedCSSRules": [{"rule": {"selectorList": {"text": ":root"}, "origin": "regular", "layers": [{"text": "fw-tokens"}], "media": [{"text": "(prefers-color-scheme: dark)"}], "style": {"cssProperties": [
      {"name": "--bg", "value": "var(--grey)", "range": {}}, {"name": "--grey", "value": "#808080", "range": {}}]}}}]}
  ]
}`

func fixtureCascade(t *testing.T) *cascade {
	t.Helper()
	var m cdp.MatchedStyles
	if err := json.Unmarshal([]byte(matchedFixture), &m); err != nil {
		t.Fatal(err)
	}
	return newCascade(m)
}

func TestCascadeWinners(t *testing.T) {
	c := fixtureCascade(t)
	cases := []struct {
		prop  string
		value string
		layer string
		level int
		found bool
	}{
		// An important declaration of a lower layer beats one of a higher layer.
		{"color", "red", "fw-base", 0, true},
		{"background-color", "var(--bg, red)", "fw-base", 0, true},
		{"padding-top", "2px", "fw-disabled", 0, true},
		{"margin", "1px", "", 0, true},
		{"cursor", "default", "", 0, true},
		{"font-size", "20px", "", 1, true},
		// width is not inherited, and the element's own value did not parse.
		{"width", "", "", 0, false},
		{"--grey", "#808080", "fw-tokens", 2, true},
		{"--none", "", "", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.prop, func(t *testing.T) {
			w, level, ok := c.lookup(tc.prop, 0)
			if ok != tc.found {
				t.Fatalf("got found %v, want %v", ok, tc.found)
			}
			if !ok {
				return
			}
			r := c.rules[w.rule]
			if got := r.decls[w.decl].longs[tc.prop]; got != tc.value || r.layer != tc.layer || level != tc.level {
				t.Errorf("got %q layer %q level %d, want %q %q %d", got, r.layer, level, tc.value, tc.layer, tc.level)
			}
		})
	}
}

func TestCascadeVars(t *testing.T) {
	c := fixtureCascade(t)
	var got []string
	for _, v := range c.vars("var(--bg, red) var(--none)", 0) {
		got = append(got, v.name)
		if want := v.name != "--none"; v.found != want {
			t.Errorf("got %s found %v, want %v", v.name, v.found, want)
		}
	}
	if want := []string{"--bg", "--grey", "--none"}; !slices.Equal(got, want) {
		t.Errorf("got vars %v, want %v", got, want)
	}
}

func TestStyleMapSources(t *testing.T) {
	m := newStyleMap([]devStyle{
		{Class: "base", Decls: map[string]string{"color": "red"}, File: "/x/proj/ui/style.go", Line: 3, Func: "ui.init"},
		{Class: "own", Decls: map[string]string{"color": "red", "width": "1px"}, Parts: []string{"base"}, File: "/x/proj/ui/own.go", Line: 9, Func: "ui.Card"},
		{Class: "merged", Decls: map[string]string{"color": "red"}, Parts: []string{"own"}},
		{Layer: "fw-tokens", Selector: `[data-theme="dark"]`, Media: "(min-width: 1px)", Decls: map[string]string{"--a": "#111"}, File: "/x/lib/theme/t.go", Line: 2},
	}, "")
	m.root = "/x/proj/"
	cases := []struct {
		name  string
		class string
		prop  string
		want  string
	}{
		{"a composed value traces to its part", "own", "color", "ui/style.go:3"},
		{"an added value traces to the composing style", "own", "width", "ui/own.go:9"},
		{"a merged class traces through its parts", "merged", "color", "ui/style.go:3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, ok := m.declEntry(tc.class, tc.prop, 0)
			if got, _ := m.location(e); !ok || got != tc.want {
				t.Errorf("got %q (found %v), want %q", got, ok, tc.want)
			}
		})
	}
	if got := m.classesIn(".merged:hover, .other"); len(got) != 1 || got[0].Source != "ui/own.go:9" {
		t.Errorf("got classes %+v, want merged with the source of its first part", got)
	}
	g, ok := m.global("fw-tokens", "[data-theme=dark]", "(min-width:1px)", "--a", "#111")
	if got, _ := m.location(g); !ok || got != "theme/t.go:2" {
		t.Errorf("got global %q (found %v), want theme/t.go:2 outside the project", got, ok)
	}
}

func TestBuildCoverage(t *testing.T) {
	m := newStyleMap([]devStyle{
		{Class: "base", File: "/p/a.go", Line: 1},
		{Class: "btn", Parts: []string{"base"}, File: "/p/a.go", Line: 2},
		{Class: "dead", File: "/p/a.go", Line: 3},
		{Class: "framework"},
		{Layer: "fw-base", Selector: "nav", Decls: map[string]string{"display": "none"}, File: "/p/a.go", Line: 4},
		{Layer: "fw-base", Selector: "aside", Decls: map[string]string{"display": "none"}, File: "/p/a.go", Line: 5},
	}, "")
	var seen coverageSeen
	seen.add(coverageSnapshot{Classes: []string{"btn"}, Rules: []coverageRule{
		{Selector: "nav", Layer: "fw-base", Text: "nav { display: none; }"},
		{Selector: "aside", Layer: "fw-base", Text: "aside { display: none; }", Matchable: true},
		{Selector: "video", Text: "video { width: 1px; }"},
		{Selector: "body", Text: "body { margin: 0px; }"},
		{Selector: `[data-fw="1"]`, Text: `[data-fw="1"] { --x: 1; }`},
	}})
	report := buildCoverage(&seen, map[string]bool{squash("body { margin: 0px; }"): true}, m)
	var unused []string
	for _, u := range report.Unused {
		unused = append(unused, u.Source)
	}
	if want := []string{"p/a.go:3", "p/a.go:4"}; !slices.Equal(unused, want) {
		t.Errorf("got unused %v, want %v", unused, want)
	}
	if len(report.NeverApplied) != 1 || report.NeverApplied[0].Selector != "aside" {
		t.Errorf("got neverApplied %+v, want aside", report.NeverApplied)
	}
	if !slices.Equal(report.Unmapped, []string{"video"}) {
		t.Errorf("got unmapped %v, want video", report.Unmapped)
	}
	// base, btn, dead, nav, aside, video, body; used are base, btn and body.
	if report.Total != 7 || report.Used != 3 {
		t.Errorf("got total %d used %d, want 7 and 3", report.Total, report.Used)
	}
}
