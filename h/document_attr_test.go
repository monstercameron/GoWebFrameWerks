package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// documentAttrItem returns the item, or the panic it raised in a dev build.
// h rejects blocked names with a panic in dev and with nil in production.
func documentAttrItem(build func() h.Item) (item h.Item, panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	return build(), false
}

// TestDocumentAttrValidation pins which names and values the document attribute
// constructors accept: owned names and blocked names are refused, and URL values
// are sanitized as in h.Attr.
func TestDocumentAttrValidation(t *testing.T) {
	cases := []struct {
		name      string
		build     func() h.Item
		wantNil   bool
		wantValue string
	}{
		{name: "static keeps value", build: func() h.Item { return h.HTMLAttr("data-theme", "dark") }, wantValue: "dark"},
		{name: "static empty is kept", build: func() h.Item { return h.BodyAttr("data-shell", "") }, wantValue: ""},
		{name: "url value sanitized", build: func() h.Item { return h.HTMLAttr("href", "javascript:alert(1)") }, wantValue: "about:blank"},
		{name: "lang owned by i18n", build: func() h.Item { return h.HTMLAttr("lang", "fr") }, wantNil: true},
		{name: "dir owned by i18n", build: func() h.Item { return h.BindBodyAttr("dir", func(*rx.Track) string { return "rtl" }) }, wantNil: true},
		{name: "bound lang owned by i18n", build: func() h.Item { return h.BindHTMLAttr("LANG", func(*rx.Track) string { return "fr" }) }, wantNil: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item, panicked := documentAttrItem(tc.build)
			if panicked {
				t.Fatalf("got a panic, want no panic")
			}
			if tc.wantNil {
				if item != nil {
					t.Fatalf("got %T, want nil", item)
				}
				return
			}
			d, ok := item.(view.HeadDirective)
			if !ok {
				t.Fatalf("got %T, want view.HeadDirective", item)
			}
			if d.Value != tc.wantValue {
				t.Fatalf("got %q, want %q", d.Value, tc.wantValue)
			}
		})
	}
}

// TestDocumentAttrBlockedNames checks that on* handlers, srcdoc and style never
// reach the document element. A dev build panics, as h.Attr does; a production
// build drops them.
func TestDocumentAttrBlockedNames(t *testing.T) {
	cases := []string{"onclick", "srcdoc", "style"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			item, panicked := documentAttrItem(func() h.Item { return h.BindHTMLAttr(name, func(*rx.Track) string { return "x" }) })
			if !panicked && item != nil {
				t.Fatalf("got %T, want a panic or nil", item)
			}
		})
	}
}

// TestDocumentAttrBindingEvaluates checks that a bound directive re-evaluates its
// getter, applies the same URL sanitization, and keeps an empty result as the
// remove signal.
func TestDocumentAttrBindingEvaluates(t *testing.T) {
	sig := rx.New("dark")
	item := h.BindHTMLAttr("data-theme", func(tr *rx.Track) string { return sig.Get(tr) })
	d, ok := item.(view.HeadDirective)
	if !ok {
		t.Fatalf("got %T, want view.HeadDirective", item)
	}
	if d.Kind != view.HTMLAttrKind {
		t.Fatalf("got kind %q, want %q", d.Kind, view.HTMLAttrKind)
	}
	for _, tc := range []struct{ set, want string }{{"dark", "dark"}, {"", ""}, {"contrast", "contrast"}} {
		sig.Set(tc.set)
		if got := d.Eval(rx.Untracked()); got != tc.want {
			t.Fatalf("after set %q got %q, want %q", tc.set, got, tc.want)
		}
	}
	href := h.BindBodyAttr("href", func(*rx.Track) string { return "javascript:alert(1)" })
	hd, ok := href.(view.HeadDirective)
	if !ok {
		t.Fatalf("got %T, want view.HeadDirective", href)
	}
	if got := hd.Eval(rx.Untracked()); got != "about:blank" {
		t.Fatalf("unsafe URL got %q, want %q", got, "about:blank")
	}
}
