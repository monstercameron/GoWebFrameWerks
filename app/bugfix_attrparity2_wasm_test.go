//go:build js && wasm

package app

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixAttrParity2Client runs the table shared with the native SSR test
// against every client mount path and requires the SSR attribute text.
func TestBugfixAttrParity2Client(t *testing.T) {
	paths := []string{"fast_template", "fast_bridge", "direct"}
	for _, tc := range bugfixAttrParity2Cases() {
		for _, path := range paths {
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				m, rt := bugfixAppDOMSetup(t, path == "fast_bridge")
				rt.js.canUseTemplateHTML = path != "direct"
				bugfixAppDOMMount(t, m, rt, &view.ElementNode{Tag: "animate", Items: tc.items})
				var got string
				var n int
				if path == "direct" {
					vals := bugfixAppDOMAttrLog(m, tc.attr)
					n = len(vals)
					if n > 0 {
						got = vals[len(vals)-1]
					}
				} else {
					got, n = bugfixAttrParity2Extract(strings.Join(m.mountedHTML, ""), tc.attr)
				}
				if (n > 0) != tc.found || n > 1 || got != tc.want {
					t.Fatalf("client %s = %q (count %d), want %q (found %v)", tc.attr, got, n, tc.want, tc.found)
				}
			})
		}
	}
}

// TestBugfixAttrParity2DynamicRoundTrip checks a dynamic animation value that
// goes safe -> unsafe -> safe emits SSR's about:blank replacement and recovers.
func TestBugfixAttrParity2DynamicRoundTrip(t *testing.T) {
	for _, direct := range []bool{false, true} {
		name := "fast"
		if direct {
			name = "direct"
		}
		t.Run(name, func(t *testing.T) {
			m, rt := bugfixAppDOMSetup(t, false)
			rt.js.canUseTemplateHTML = !direct
			sig := rx.New("0;1")
			node := &view.ElementNode{Tag: "animate", Items: []view.Item{
				view.DynamicAttr{Name: "values", Eval: func(tok view.TrackToken) string { return sig.Get(tok.(*rx.Track)) }},
			}}
			bugfixAppDOMMount(t, m, rt, node)
			sig.Set("0;javascript:alert(1)")
			sig.Set("0;2")
			var want []string
			if direct {
				want = []string{"0;1", "0; about:blank", "0;2"}
			} else {
				want = []string{"0; about:blank", "0;2"}
				if v, _ := bugfixAttrParity2Extract(strings.Join(m.mountedHTML, ""), "values"); v != "0;1" {
					t.Fatalf("initial html values = %q, want 0;1", v)
				}
			}
			got := bugfixAppDOMAttrLog(m, "values")
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("setAttribute(values) sequence = %v, want %v", got, want)
			}
		})
	}
}
