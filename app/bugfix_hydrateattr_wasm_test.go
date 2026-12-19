//go:build js && wasm

package app

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func bugfixHydrateAttrEval(v string) func(view.TrackToken) string {
	return func(view.TrackToken) string { return v }
}

func TestBugfixHydrateAttrBlocked(t *testing.T) {
	tests := []struct {
		name string
		attr string
		want bool
	}{
		{"style", "style", true},
		{"STYLE upper", "STYLE", true},
		{"onclick", "onclick", true},
		{"srcdoc", "srcdoc", true},
		{"title", "title", false},
		{"styles", "styles", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isBlockedAttrHydrate(tc.attr); got != tc.want {
				t.Errorf("isBlockedAttrHydrate(%q) = %v, want %v", tc.attr, got, tc.want)
			}
		})
	}
}

func TestBugfixHydrateAttrKindAndSanitize(t *testing.T) {
	tests := []struct {
		name     string
		attr     string
		val      string
		wantKind attrKind
		wantOut  string
		wantKeep bool
	}{
		{"href blocks javascript", "href", "javascript:alert(1)", attrKindURL, "about:blank", true},
		{"srcset keeps safe candidate", "srcset", "javascript:x 1x, https://e.com/a.png 2x", attrKindSrcset, "https://e.com/a.png 2x", true},
		{"srcset empty dropped", "SRCSET", "javascript:x 1x", attrKindSrcset, "", false},
		{"values unsafe segment replaced", "values", "0;javascript:alert(1)", attrKindAnimValues, "0; about:blank", true},
		{"to vbscript replaced", "to", " VBScript:x", attrKindAnim, "about:blank", true},
		{"by data replaced", "by", "data:text/html,x", attrKindAnim, "about:blank", true},
		{"values numeric kept", "values", "0;10;20", attrKindAnimValues, "0;10;20", true},
		{"plain untouched", "title", "javascript:ok", attrKindPlain, "javascript:ok", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			kind := attrKindHydrate(tc.attr)
			if kind != tc.wantKind {
				t.Fatalf("attrKindHydrate(%q) = %v, want %v", tc.attr, kind, tc.wantKind)
			}
			out, keep := sanitizeAttrValue(kind, tc.val, false)
			if keep != tc.wantKeep || (keep && out != tc.wantOut) {
				t.Errorf("sanitizeAttrValue = (%q, %v), want (%q, %v)", out, keep, tc.wantOut, tc.wantKeep)
			}
		})
	}
}

func TestBugfixHydrateAttrCollectItems(t *testing.T) {
	el := &view.ElementNode{Tag: "div", Items: []view.Item{
		view.DynamicAttr{Name: "title", Eval: bugfixHydrateAttrEval("early")},
		view.DynamicAttr{Name: "STYLE", Eval: bugfixHydrateAttrEval("color:red")},
		view.DynamicBoolAttr{Name: "Style", Eval: func(view.TrackToken) bool { return true }},
		view.DynamicBoolAttr{Name: "hidden", Eval: func(view.TrackToken) bool { return true }},
		view.DynamicAttr{Name: "TITLE", Eval: bugfixHydrateAttrEval("late")},
	}}
	items, isDynamic, _, _ := collectHydrateElemItems(el, false, true)
	if !isDynamic {
		t.Errorf("isDynamic = false, want true (SSR marks the element dynamic)")
	}
	if len(items.dynAttrs) != 1 || items.dynAttrs[0].Name != "TITLE" {
		t.Errorf("dynAttrs = %+v, want only the last TITLE writer", items.dynAttrs)
	}
	if len(items.dynBools) != 1 || items.dynBools[0].Name != "hidden" {
		t.Errorf("dynBools = %+v, want only hidden", items.dynBools)
	}
}
