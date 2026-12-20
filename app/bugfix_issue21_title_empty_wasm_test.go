//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue21BoundTitleEmptiedIsRestored covers a reactive head.BindTitle
// whose value becomes empty on the same page. The previous title must not stay
// in document.title, neither at once nor after navigating away.
func TestBugfixIssue21BoundTitleEmptiedIsRestored(t *testing.T) {
	d := bugfixIssue21NewDOM(t)
	d.doc.Set("title", "Shell")
	hm := newHeadManager(&jsGlobals{doc: d.doc})
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	name := rx.New("Page A")
	hm.apply(ctx, view.HeadDirective{Kind: "bindTitle", Eval: func(tok view.TrackToken) string {
		tr, ok := tok.(*rx.Track)
		if !ok {
			tr = rx.Untracked()
		}
		return name.Get(tr)
	}})
	if got := d.doc.Get("title").String(); got != "Page A" {
		t.Fatalf("title with a bound value got %q, want %q", got, "Page A")
	}

	name.Set("")
	if got := d.doc.Get("title").String(); got != "Shell" {
		t.Fatalf("title after the bound value emptied got %q, want shell title %q", got, "Shell")
	}

	name.Set("Page B")
	hm.reset()
	if got := d.doc.Get("title").String(); got != "Shell" {
		t.Fatalf("title after navigating away got %q, want %q", got, "Shell")
	}
}
