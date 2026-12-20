package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue28BindAttrEmptyValueContract pins the documented contract for
// h.BindAttr: a dynamic value of "" is the remove signal, while a static
// h.Alt("") keeps alt="" in the markup. Neither behaviour changes; the GoDoc
// now states the difference.
func TestBugfixIssue28BindAttrEmptyValueContract(t *testing.T) {
	cases := []struct {
		name   string
		item   h.Item
		static h.Item
		want   string
	}{
		{name: "alt", item: h.BindAttr("alt", func(*rx.Track) string { return "" }), static: h.Alt(""), want: ""},
		{name: "data", item: h.BindAttr("data-flag", func(*rx.Track) string { return "" }), static: h.Data("flag", ""), want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dyn, ok := tc.item.(view.DynamicAttr)
			if !ok {
				t.Fatalf("got %T, want view.DynamicAttr", tc.item)
			}
			if got := dyn.Eval(rx.Untracked()); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if _, ok := tc.static.(view.Attr); !ok {
				t.Fatalf("got %T for static empty attribute, want view.Attr", tc.static)
			}
		})
	}
}

func TestBindEmptyAttrKeepsEmptyAttribute(t *testing.T) {
	item := h.BindEmptyAttr("alt", func(*rx.Track) string { return "" })
	dyn, ok := item.(view.DynamicAttr)
	if !ok {
		t.Fatalf("got %T, want view.DynamicAttr", item)
	}
	if got := dyn.Eval(rx.Untracked()); got != "" {
		t.Fatalf("got %q, want empty string", got)
	}
	if !dyn.KeepEmpty {
		t.Fatal("got KeepEmpty false, want true")
	}
}
