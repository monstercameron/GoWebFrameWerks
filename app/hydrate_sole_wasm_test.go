//go:build js && wasm

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestSoleChildBindHydrates checks a bound value that is its element's only
// child: the server writes no closing marker, hydration adopts the text node
// (or adds one for an empty value) and updates it, and the markup of an older
// server, which closed the slot, still hydrates.
func TestSoleChildBindHydrates(t *testing.T) {
	name := rx.New("")
	count := rx.New(7)
	tree := func() h.Node {
		return h.Div(
			h.Span(h.Text(name.Get)),
			h.Span(h.TextInt(count.Get)),
			h.P(h.Text(func(*rx.Track) string { return "a & <b>" })),
		)
	}
	// TestSoleChildBindMarkup pins this as what the server writes.
	current := `<div><span><!--$0--></span><span><!--$1-->7</span><p><!--$2-->a &amp; &lt;b&gt;</p></div>`
	older := `<div><span><!--$0--><!--/0--></span><span><!--$1-->7<!--/1--></span><p><!--$2-->a &amp; &lt;b&gt;<!--/2--></p></div>`

	for _, tc := range []struct{ label, html string }{{"current", current}, {"older", older}} {
		for _, lostCursor := range []bool{false, true} {
			d := newFakeDOM(t)
			var reported []error
			a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
			ctx, owner, rt := newTestWasmRuntime(t, a)
			root := d.makeDiv("app")
			root.Set("innerHTML", tc.html)
			node := tree()
			if lostCursor {
				// A leading text node makes the hydrator look markers up by scope.
				root.Get("firstChild").Call("insertBefore", d.doc.Call("createComment", "x"), root.Get("firstChild").Get("firstChild"))
				node = h.Fragment(node)
			}
			if err := hydrateRoot(ctx, rt, root, node); err != nil {
				t.Fatalf("%s lostCursor=%v: hydrateRoot: %v", tc.label, lostCursor, err)
			}
			name.Set("Ann")
			count.Set(8)
			html := root.Get("innerHTML").String()
			for _, part := range []string{"<!--$0-->Ann", "<!--$1-->8"} {
				if !strings.Contains(html, part) {
					t.Errorf("%s lostCursor=%v: updated DOM %s lacks %q", tc.label, lostCursor, html, part)
				}
			}
			if len(reported) != 0 {
				t.Errorf("%s lostCursor=%v: hydration reported %v", tc.label, lostCursor, reported)
			}
			name.Set("")
			count.Set(7)
			owner.Dispose()
		}
	}
}

// TestSoleChildBindMismatch checks that a slot with no closing marker is only
// accepted when at most its text follows: anything else is a mismatch.
func TestSoleChildBindMismatch(t *testing.T) {
	d := newFakeDOM(t)
	var reported []error
	a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
	ctx, owner, rt := newTestWasmRuntime(t, a)
	defer owner.Dispose()
	root := d.makeDiv("app")
	root.Set("innerHTML", `<span><!--x--><!--$0-->1<b>stray</b></span>`)
	err := hydrateRoot(ctx, rt, root, h.Span(h.TextInt(rx.New(1).Get)))
	if err == nil || errCodeOf(err) != errcode.HydrateMismatch {
		t.Fatalf("hydrateRoot = %v (reported %v), want %s", err, reported, errcode.HydrateMismatch)
	}
}

// TestSoleChildBindInBatchedRows checks the string-scanning row hydrator: rows
// whose cells hold sole-child binds hydrate without creating nodes, and both a
// shown and an empty value update in place.
func TestSoleChildBindInBatchedRows(t *testing.T) {
	d := newFakeDOM(t)
	var reported []error
	a := &App{onError: func(_ context.Context, err error) { reported = append(reported, err) }}
	ctx, owner, rt := newTestWasmRuntime(t, a)
	defer owner.Dispose()

	list := rx.NewKeyedList([]string{"a", "b"}, func(s string) string { return s })
	suffix := rx.New("")
	build := func() h.Node {
		return h.Table(h.Tbody(h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Tr(h.Td(h.Text(item.Get)), h.Td(h.Text(suffix.Get)))
		})))
	}
	html := `<table><tbody><!--$0-->` +
		`<!--$0:K:a--><tr><td><!--$0:K:a.0-->a</td><td><!--$0:K:a.1--></td></tr><!--/0:K-->` +
		`<!--$0:K:b--><tr><td><!--$0:K:b.0-->b</td><td><!--$0:K:b.1--></td></tr><!--/0:K-->` +
		`<!--/0--></tbody></table>`
	root := d.makeDiv("app")
	root.Set("innerHTML", html)
	cell := root.Get("firstChild").Get("firstChild").Get("children").Index(0).Get("children").Index(0)
	text := cell.Get("lastChild")
	d.resetCounts()
	if err := hydrateRoot(ctx, rt, root, build()); err != nil {
		t.Fatalf("hydrateRoot: %v", err)
	}
	d.syncCounts()
	if d.createElementCalls != 0 || d.createTextCalls != 0 || len(reported) != 0 {
		t.Fatalf("hydration created elems=%d texts=%d, reported %v", d.createElementCalls, d.createTextCalls, reported)
	}
	// Only the string scanner leaves the row markers in place after hydration.
	if !strings.Contains(root.Get("innerHTML").String(), "<!--$0:K:a-->") {
		t.Fatalf("rows fell back from the batched hydrator: %s", root.Get("innerHTML").String())
	}
	if !cell.Get("lastChild").Equal(text) {
		t.Fatalf("hydration replaced the first cell's text node")
	}
	suffix.Set("!")
	if got := root.Get("textContent").String(); got != "a!b!" {
		t.Fatalf("updated text = %q, want a!b!", got)
	}
}
