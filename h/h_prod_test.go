//go:build production

package h_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestProdBlockedAttrsAndElemTagsDropNoOp(t *testing.T) {
	for _, badAttr := range []string{
		"style", "STYLE", " style ", "\x00style\t",
		"onclick", "ONLOAD", "srcdoc", " onerror ",
		" href ", `id="x" onclick="alert(1)"`, "x onclick=alert(1) y",
		"a=b", "a>b", "a/b", `a"b`, "a'b", "1bad", "-bad", "",
	} {
		t.Run("attr_"+badAttr, func(t *testing.T) {
			if got := h.Attr(badAttr, "x"); got != nil {
				t.Fatalf("Attr(%q) = %#v, want nil in production", badAttr, got)
			}
			if got := h.BindAttr(badAttr, func(*rx.Track) string { return "x" }); got != nil {
				t.Fatalf("BindAttr(%q) = %#v, want nil in production", badAttr, got)
			}
			if got := h.BindBoolAttr(badAttr, func(*rx.Track) bool { return true }); got != nil {
				t.Fatalf("BindBoolAttr(%q) = %#v, want nil in production", badAttr, got)
			}
			if got := h.UnsafeURL(badAttr, "x"); got != nil {
				t.Fatalf("UnsafeURL(%q) = %#v, want nil in production", badAttr, got)
			}
		})
	}

	for _, badSuffix := range []string{
		"", "aria-", "data-", "label onclick=alert(1)", `label" onclick="alert(1)`, "a=b", "a>b", "a/b", " label",
	} {
		t.Run("aria_data_"+badSuffix, func(t *testing.T) {
			if badSuffix != "data-" {
				if got := h.Aria(badSuffix, "x"); got != nil {
					t.Fatalf("Aria(%q) = %#v, want nil in production", badSuffix, got)
				}
			}
			if badSuffix != "aria-" {
				if got := h.Data(badSuffix, "x"); got != nil {
					t.Fatalf("Data(%q) = %#v, want nil in production", badSuffix, got)
				}
			}
		})
	}

	for _, badTag := range []string{
		"script", "SCRIPT", " script ", "\x00script",
		"style", "STYLE",
		"iframe", "object", "embed", "base", "meta", "applet", "frame", "frameset",
		"div onclick=alert(1)", "div><script>", "div/onload=alert(1)", `div"x"`, " div", "div ", "1div", "-div", "",
	} {
		t.Run("elem_"+badTag, func(t *testing.T) {
			got := h.Elem(badTag, h.Text("x"))
			if _, ok := got.(view.NoneNode); !ok {
				t.Fatalf("Elem(%q) = %#v, want view.NoneNode in production", badTag, got)
			}
		})
	}

	// Sanitization helpers remain active in production.
	if a := h.Srcset("ok.png 1x, javascript:alert(1) 2x").(view.Attr); a.Value != "ok.png 1x" {
		t.Fatalf("Srcset got %q, want %q", a.Value, "ok.png 1x")
	}
	if a := h.Attr("to", "javascript:alert(1)").(view.Attr); a.Value != "about:blank" {
		t.Fatalf("Attr(to) got %q, want %q", a.Value, "about:blank")
	}
}

func TestProdForSliceDuplicateKeySkipsWithoutPanic(t *testing.T) {
	type row struct{ ID int }
	sliceSig := rx.NewEqual([]row{{1}, {1}}, nil)
	fsNode := h.ForSlice(sliceSig.Get, func(r row) int { return r.ID }, func(a, b row) bool { return a == b },
		func(_ context.Context, _ rx.Read[row], _ rx.Read[int]) h.Node {
			return h.Text("x")
		}).(*view.ForNode)
	rows := fsNode.Rows(nil)
	if len(rows) != 1 || rows[0].Key != "1" {
		t.Fatalf("got %+v, want 1 deduplicated row in production", rows)
	}
}
