//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestBugfixIssue21TitleRestoredOnNavigation covers the title part of #21 APP-04:
// after a page that set a title, navigating to a page without one must restore
// the shell title rather than keep the previous page's title.
func TestBugfixIssue21TitleRestoredOnNavigation(t *testing.T) {
	d := bugfixIssue21NewDOM(t)
	d.doc.Set("title", "Shell")
	hm := newHeadManager(&jsGlobals{doc: d.doc})
	ctx := context.Background()

	hm.apply(ctx, view.HeadDirective{Kind: "title", Value: "Page A"})
	if got := d.doc.Get("title").String(); got != "Page A" {
		t.Fatalf("title after page A got %q, want %q", got, "Page A")
	}
	hm.reset()
	if got := d.doc.Get("title").String(); got != "Shell" {
		t.Fatalf("title after reset to a page without a title got %q, want %q", got, "Shell")
	}
}

// bugfixIssue21ServerTitle adds the <title data-fw-head> the server renders for a
// page-owned head.Title, as it would appear on an SSR first load.
func bugfixIssue21ServerTitle(d *bugfixIssue21DOM, text string) {
	el := d.newEl("title")
	el.setAttr("data-fw-head", "")
	el.js.Set("textContent", text)
	d.appendKid(d.head, el)
}

// TestBugfixIssue21TitleSSRFirstLoad covers the common path: the server rendered
// the first page's title with the marker, and navigating to a page without a
// title must not keep it. With no document-owned title the base is "".
func TestBugfixIssue21TitleSSRFirstLoad(t *testing.T) {
	d := bugfixIssue21NewDOM(t)
	bugfixIssue21ServerTitle(d, "Page A")
	hm := newHeadManager(&jsGlobals{doc: d.doc})
	ctx := context.Background()

	hm.apply(ctx, view.HeadDirective{Kind: "title", Value: "Page A"})
	hm.reset()
	if got := d.doc.Get("title").String(); got != "" {
		t.Fatalf("title after navigating from SSR page A to a page without a title got %q, want %q", got, "")
	}
	if el := d.headChild("title"); el != nil {
		if _, marked := el.attr("data-fw-head"); marked {
			t.Fatalf("server-rendered page title survived reset")
		}
	}
}

// TestBugfixIssue21TitleCustomDocument covers a custom document with its own
// <title>: the client base is that document title, and navigating away restores
// it after the page's marked title is replaced.
func TestBugfixIssue21TitleCustomDocument(t *testing.T) {
	d := bugfixIssue21NewDOM(t)
	site := d.newEl("title")
	site.js.Set("textContent", "Site")
	d.appendKid(d.head, site)
	bugfixIssue21ServerTitle(d, "Page A")
	hm := newHeadManager(&jsGlobals{doc: d.doc})
	ctx := context.Background()

	hm.apply(ctx, view.HeadDirective{Kind: "title", Value: "Page A"})
	hm.reset()
	if got := d.doc.Get("title").String(); got != "Site" {
		t.Fatalf("title after reset with a custom document title got %q, want %q", got, "Site")
	}
}
