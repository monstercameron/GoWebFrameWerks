//go:build !js || !wasm

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func bugfixSSR2Render(el *view.ElementNode) string {
	return RenderNodeSSR(context.Background(), el, nil, nil, nil)
}

func TestBugfixSSR2RawAttrHardening(t *testing.T) {
	tests := []struct {
		name     string
		el       *view.ElementNode
		want     []string
		wantNone []string
	}{
		{
			name: "duplicate attr differing only by case keeps one",
			el: &view.ElementNode{Tag: "div", Items: []view.Item{
				view.Attr{Name: "title", Value: "a", Set: true},
				view.Attr{Name: "TITLE", Value: "b", Set: true},
			}},
			want:     []string{`title="b"`},
			wantNone: []string{`title="a"`},
		},
		{
			name: "raw style attr dropped",
			el: &view.ElementNode{Tag: "div", Items: []view.Item{
				view.Attr{Name: "style", Value: "color:red", Set: true},
			}},
			wantNone: []string{"style", "color:red"},
		},
		{
			name: "dynamic style attr dropped",
			el: &view.ElementNode{Tag: "div", Items: []view.Item{
				view.DynamicAttr{Name: "STYLE", Eval: func(view.TrackToken) string { return "color:red" }},
				view.DynamicBoolAttr{Name: "Style", Eval: func(view.TrackToken) bool { return true }},
			}},
			wantNone: []string{"tyle"},
		},
		{
			name: "svg anim attrs sanitized on raw attr",
			el: &view.ElementNode{Tag: "animate", Items: []view.Item{
				view.Attr{Name: "values", Value: "javascript:alert(1);https://example.com", Set: true},
				view.Attr{Name: "to", Value: "javascript:alert(1)", Set: true, BypassURLSanitize: true},
				view.Attr{Name: "from", Value: " VBScript:x", Set: true},
				view.Attr{Name: "by", Value: "data:text/html,x", Set: true},
			}},
			want:     []string{`values="about:blank"`, `to="about:blank"`, `from="about:blank"`, `by="about:blank"`},
			wantNone: []string{"javascript:", "vbscript:", "data:"},
		},
		{
			name: "svg anim attrs sanitized on dynamic attr",
			el: &view.ElementNode{Tag: "animate", Items: []view.Item{
				view.DynamicAttr{Name: "to", Eval: func(view.TrackToken) string { return "javascript:alert(1)" }},
			}},
			want:     []string{`to="about:blank"`},
			wantNone: []string{"javascript:"},
		},
		{
			name: "unsafe later part of values replaced",
			el: &view.ElementNode{Tag: "animate", Items: []view.Item{
				view.Attr{Name: "values", Value: "https://example.com;javascript:alert(1)", Set: true},
			}},
			want:     []string{`values="https://example.com; about:blank"`},
			wantNone: []string{"javascript:"},
		},
		{
			name: "benign anim value untouched",
			el: &view.ElementNode{Tag: "animate", Items: []view.Item{
				view.Attr{Name: "values", Value: "0;10;20", Set: true},
			}},
			want: []string{`values="0;10;20"`},
		},
		{
			name: "nested script inside script is dropped",
			el: &view.ElementNode{Tag: "script", Items: []view.Item{
				&view.ElementNode{Tag: "script", Items: []view.Item{view.TextNode{Content: "alert(1)"}}},
			}},
			want:     []string{"<script></script>"},
			wantNone: []string{"alert(1)"},
		},
		{
			name: "nested style inside script is dropped",
			el: &view.ElementNode{Tag: "script", Items: []view.Item{
				&view.ElementNode{Tag: "style", Items: []view.Item{view.TextNode{Content: "a{}"}}},
			}},
			want: []string{"<script></script>"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := bugfixSSR2Render(tc.el)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("got %q, want substring %q", got, w)
				}
			}
			for _, w := range tc.wantNone {
				if strings.Contains(strings.ToLower(got), strings.ToLower(w)) {
					t.Errorf("got %q, want no %q", got, w)
				}
			}
		})
	}
}
