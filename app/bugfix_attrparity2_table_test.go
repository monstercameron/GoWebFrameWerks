package app

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// bugfixAttrParity2Case is one input shared by the native SSR test and the
// js/wasm client-mount test, so the two renderers are pinned to the same
// expected attribute text.
type bugfixAttrParity2Case struct {
	name  string
	attr  string // attribute to inspect (case-insensitive)
	items []view.Item
	want  string // expected attribute value
	found bool   // whether the attribute must be present
}

func bugfixAttrParity2Eval(v string) func(view.TrackToken) string {
	return func(view.TrackToken) string { return v }
}

func bugfixAttrParity2Cases() []bugfixAttrParity2Case {
	attr := func(n, v string) view.Item { return view.Attr{Name: n, Value: v, Set: true} }
	dyn := func(n, v string) view.Item { return view.DynamicAttr{Name: n, Eval: bugfixAttrParity2Eval(v)} }
	return []bugfixAttrParity2Case{
		{"dup last wins", "title", []view.Item{attr("title", "a"), attr("TITLE", "b")}, "b", true},
		{"blocked name pair emits nothing", "onclick", []view.Item{attr("onclick", "x"), attr("ONCLICK", "y")}, "", false},
		{"raw style pair emits nothing", "style", []view.Item{attr("style", "color:red"), attr("STYLE", "color:blue")}, "", false},
		{"valid then empty static srcset keeps earlier", "srcset", []view.Item{attr("srcset", "a.png 1x"), attr("SRCSET", "javascript:x 1x")}, "a.png 1x", true},
		{"valid then empty dynamic srcset keeps earlier", "srcset", []view.Item{attr("srcset", "a.png 1x"), dyn("SrcSet", "javascript:x 1x")}, "a.png 1x", true},
		{"dynamic valid then empty static srcset keeps earlier", "srcset", []view.Item{dyn("srcset", "a.png 1x"), attr("SRCSET", "javascript:x 1x")}, "a.png 1x", true},
		{"valid then later safe srcset overrides", "srcset", []view.Item{attr("srcset", "a.png 1x"), attr("SRCSET", "b.png 2x")}, "b.png 2x", true},
		{"valid then unsafe values overrides with about:blank", "values", []view.Item{attr("values", "1;2"), attr("VALUES", "javascript:x")}, "about:blank", true},
		{"valid then unsafe dynamic to overrides", "to", []view.Item{attr("to", "1"), dyn("TO", "javascript:x")}, "about:blank", true},
		{"single unsafe segment replaced", "values", []view.Item{attr("values", "0;javascript:alert(1);2")}, "0; about:blank; 2", true},
		{"obfuscated scheme", "values", []view.Item{attr("values", "  JaVa\tScRiPt:alert(1)")}, "about:blank", true},
		{"obfuscated segment", "values", []view.Item{attr("values", "1; VbScRiPt:x ;3")}, "1; about:blank; 3", true},
		{"data scheme in from", "from", []view.Item{attr("from", "data:text/html,x")}, "about:blank", true},
		{"bypass never exempts by", "by", []view.Item{view.Attr{Name: "by", Value: "javascript:x", Set: true, BypassURLSanitize: true}}, "about:blank", true},
		{"safe values untouched", "values", []view.Item{attr("values", "0;5;10")}, "0;5;10", true},
	}
}

// bugfixAttrParity2Extract returns the value of the first attribute named name
// (ASCII case-insensitive) in html, plus the number of occurrences.
func bugfixAttrParity2Extract(html, name string) (val string, count int) {
	low := strings.ToLower(html)
	needle := " " + strings.ToLower(name) + `="`
	for from := 0; ; {
		i := strings.Index(low[from:], needle)
		if i < 0 {
			return val, count
		}
		start := from + i + len(needle)
		end := strings.IndexByte(html[start:], '"')
		if end < 0 {
			return val, count
		}
		if count == 0 {
			val = html[start : start+end]
		}
		count++
		from = start + end
	}
}
