package head_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestCollectorDocumentAttrs checks the SSR precedence for html and body
// attributes: the last directive in tree order wins, and a bound directive that
// evaluates to "" removes the attribute from the collected set.
func TestCollectorDocumentAttrs(t *testing.T) {
	cases := []struct {
		name  string
		items []view.HeadDirective
		want  []head.Attr
	}{
		{
			name:  "last wins and keeps first position",
			items: []view.HeadDirective{{Kind: view.HTMLAttrKind, Key: "data-theme", Value: "light"}, {Kind: view.HTMLAttrKind, Key: "data-x", Value: "1"}, {Kind: view.HTMLAttrKind, Key: "data-theme", Value: "dark"}},
			want:  []head.Attr{{Name: "data-theme", Value: "dark"}, {Name: "data-x", Value: "1"}},
		},
		{
			name: "bound empty removes",
			items: []view.HeadDirective{
				{Kind: view.HTMLAttrKind, Key: "data-theme", Value: "light"},
				{Kind: view.HTMLAttrKind, Key: "data-theme", Eval: func(view.TrackToken) string { return "" }},
			},
			want: nil,
		},
		{
			name:  "static empty kept",
			items: []view.HeadDirective{{Kind: view.HTMLAttrKind, Key: "data-flag", Value: ""}},
			want:  []head.Attr{{Name: "data-flag", Value: ""}},
		},
		{
			name:  "missing key ignored",
			items: []view.HeadDirective{{Kind: view.HTMLAttrKind, Value: "x"}},
			want:  nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := head.NewCollector()
			for _, d := range tc.items {
				c.Add(d)
			}
			got := c.HTMLAttrs()
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

// TestCollectorBodyAttrsSeparateFromHTML checks body directives do not leak into
// the html set, and that a bound binding evaluates through the collector.
func TestCollectorBodyAttrsSeparateFromHTML(t *testing.T) {
	sig := rx.New("app")
	c := head.NewCollector()
	c.Add(h.HTMLAttr("data-theme", "dark").(view.HeadDirective))
	c.Add(h.BindBodyAttr("data-shell", func(tr *rx.Track) string { return sig.Get(tr) }).(view.HeadDirective))
	if got := c.HTMLAttrs(); len(got) != 1 || got[0].Name != "data-theme" {
		t.Fatalf("got %v, want only data-theme on html", got)
	}
	if got := c.BodyAttrs(); len(got) != 1 || got[0] != (head.Attr{Name: "data-shell", Value: "app"}) {
		t.Fatalf("got %v, want data-shell=app on body", got)
	}
}
