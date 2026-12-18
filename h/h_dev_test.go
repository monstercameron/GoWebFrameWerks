//go:build !production

package h_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestDevBlockedStyleAndElemTags(t *testing.T) {
	for _, badAttr := range []string{
		"style", "STYLE", " style ", "\x00style\t",
		"onclick", "ONLOAD", "srcdoc", " onerror ",
		" href ", "id=\"x\" onclick=\"alert(1)\"", "x onclick=alert(1) y",
		"a=b", "a>b", "a/b", "a\"b", "a'b", "1bad", "-bad", "",
	} {
		t.Run("attr_"+badAttr, func(t *testing.T) {
			assertPanicsCode(t, errcode.SecUnsafeAttr, func() { h.Attr(badAttr, "x") })
			assertPanicsCode(t, errcode.SecUnsafeAttr, func() {
				h.BindAttr(badAttr, func(*rx.Track) string { return "x" })
			})
			assertPanicsCode(t, errcode.SecUnsafeAttr, func() {
				h.BindBoolAttr(badAttr, func(*rx.Track) bool { return true })
			})
			assertPanicsCode(t, errcode.SecUnsafeAttr, func() { h.UnsafeURL(badAttr, "x") })
		})
	}

	for _, badSuffix := range []string{
		"", "label onclick=alert(1)", `label" onclick="alert(1)`, "a=b", "a>b", "a/b", " label",
	} {
		t.Run("aria_data_"+badSuffix, func(t *testing.T) {
			assertPanicsCode(t, errcode.SecUnsafeAttr, func() { h.Aria(badSuffix, "x") })
			assertPanicsCode(t, errcode.SecUnsafeAttr, func() { h.Data(badSuffix, "x") })
		})
	}
	assertPanicsCode(t, errcode.SecUnsafeAttr, func() { h.Aria("aria-", "x") })
	assertPanicsCode(t, errcode.SecUnsafeAttr, func() { h.Data("data-", "x") })

	// Valid identifier characters in attributes (:, _, ., -).
	for _, okAttr := range []string{"_private", ":colon", "xml:lang", "data-a.b_c"} {
		a, ok := h.Attr(okAttr, "v").(view.Attr)
		if !ok || a.Name != okAttr || a.Value != "v" {
			t.Fatalf("Attr(%q) = %#v, want view.Attr", okAttr, a)
		}
	}

	for _, badTag := range []string{
		"script", "SCRIPT", " script ", "\x00script",
		"style", "STYLE",
		"iframe", "object", "embed", "base", "meta", "applet", "frame", "frameset",
		"div onclick=alert(1)", "div><script>", "div/onload=alert(1)", `div"x"`, " div", "div ", "1div", "-div", "",
	} {
		t.Run("elem_"+badTag, func(t *testing.T) {
			assertPanicsCode(t, errcode.SecUnsafeAttr, func() { h.Elem(badTag, h.Text("x")) })
		})
	}

	// Custom benign tags are still allowed via Elem.
	custom, ok := h.Elem("custom-card", h.ID("c1")).(*view.ElementNode)
	if !ok || custom.Tag != "custom-card" {
		t.Fatalf("Elem(custom-card) = %#v, want ElementNode", custom)
	}
}

func TestDevForSliceDuplicateKeyPanics(t *testing.T) {
	type row struct{ ID int }
	sliceSig := rx.NewEqual([]row{{1}, {1}}, nil)
	fsNode := h.ForSlice(sliceSig.Get, func(r row) int { return r.ID }, func(a, b row) bool { return a == b },
		func(_ context.Context, _ rx.Read[row], _ rx.Read[int]) h.Node {
			return h.Text("x")
		}).(*view.ForNode)
	assertPanicsCode(t, errcode.RXDupKey, func() { fsNode.Rows(nil) })
}
