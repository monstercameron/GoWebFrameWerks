//go:build js && wasm

package app

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestBugfixIssue21HeadDirectivesApplied covers the preload, alternate and
// JSON-LD part of #21 APP-04: the client head manager must emit these as
// data-fw-head elements, as SSR does, and reset must remove them on navigation.
func TestBugfixIssue21HeadDirectivesApplied(t *testing.T) {
	cases := []struct {
		name     string
		dir      view.HeadDirective
		wantTag  string
		wantAttr map[string]string
	}{
		{
			name:     "preload with as and fetchpriority",
			dir:      view.HeadDirective{Kind: "preload", Key: "/a.css", Value: "style\x00\x00\x00high"},
			wantTag:  "link",
			wantAttr: map[string]string{"rel": "preload", "href": "/a.css", "as": "style", "fetchpriority": "high"},
		},
		{
			name:     "alternate with hreflang",
			dir:      view.HeadDirective{Kind: "alternate", Key: "fr", Value: "/fr"},
			wantTag:  "link",
			wantAttr: map[string]string{"rel": "alternate", "hreflang": "fr", "href": "/fr"},
		},
		{
			// sanitize.URL maps an unsafe scheme to about:blank, as head.Alternate does on SSR.
			name:     "alternate with unsafe href becomes about:blank",
			dir:      view.HeadDirective{Kind: "alternate", Key: "fr", Value: "javascript:alert(1)"},
			wantTag:  "link",
			wantAttr: map[string]string{"rel": "alternate", "hreflang": "fr", "href": "about:blank"},
		},
		{
			name:     "jsonld script",
			dir:      view.HeadDirective{Kind: "jsonld", Value: `{"@type":"Thing"}`},
			wantTag:  "script",
			wantAttr: map[string]string{"type": "application/ld+json"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := bugfixIssue21NewDOM(t)
			hm := newHeadManager(&jsGlobals{doc: d.doc})
			hm.apply(context.Background(), tc.dir)

			if n := len(d.head.kids); n != 1 {
				t.Fatalf("head children got %d, want 1", n)
			}
			el := d.head.kids[0]
			if el.tag != tc.wantTag {
				t.Fatalf("tag got %q, want %q", el.tag, tc.wantTag)
			}
			if _, ok := el.attr("data-fw-head"); !ok {
				t.Fatal("element missing data-fw-head marker")
			}
			for k, want := range tc.wantAttr {
				if got, _ := el.attr(k); got != want {
					t.Fatalf("attr %q got %q, want %q", k, got, want)
				}
			}
			if tc.dir.Kind == "jsonld" {
				if got := el.js.Get("textContent").String(); got != tc.dir.Value {
					t.Fatalf("textContent got %q, want %q", got, tc.dir.Value)
				}
			}

			hm.reset()
			if n := len(d.head.kids); n != 0 {
				t.Fatalf("head children after reset got %d, want 0", n)
			}
		})
	}
}

// TestBugfixIssue21PreloadCodecMatchesHead pins the client decoder to the
// encoding head.Preload produces, so the two sides cannot drift apart.
func TestBugfixIssue21PreloadCodecMatchesHead(t *testing.T) {
	d, ok := head.Preload("/a.css", "style", head.WithCrossOrigin("anonymous"),
		head.WithPreloadType("text/css"), head.WithFetchPriority("high")).(view.HeadDirective)
	if !ok {
		t.Fatal("head.Preload did not return a view.HeadDirective")
	}
	as, co, mt, fp := decodeHeadPreloadValue(d.Value)
	if as != "style" || co != "anonymous" || mt != "text/css" || fp != "high" {
		t.Fatalf("decoded got (%q,%q,%q,%q), want (style,anonymous,text/css,high)", as, co, mt, fp)
	}
}

// TestJSONLDAfterHydrationIsNotDuplicated covers server-rendered JSON-LD: it
// already carries data-fw-head and hydration does not reset the head, so the
// client applying the same directive must reuse it. A different value is still
// appended, and a navigation reset still clears them.
func TestJSONLDAfterHydrationIsNotDuplicated(t *testing.T) {
	const ld = `{"@type":"Thing"}`
	d := bugfixIssue21NewDOM(t)
	server := d.newEl("script")
	server.setAttr("type", "application/ld+json")
	server.setAttr("data-fw-head", "")
	server.js.Set("textContent", ld)
	d.appendKid(d.head, server)

	hm := newHeadManager(&jsGlobals{doc: d.doc})
	dir := view.HeadDirective{Kind: "jsonld", Value: ld}
	hm.apply(context.Background(), dir)
	hm.apply(context.Background(), dir)
	if n := len(d.head.kids); n != 1 {
		t.Fatalf("JSON-LD scripts after hydration = %d, want 1", n)
	}

	hm.apply(context.Background(), view.HeadDirective{Kind: "jsonld", Value: `{"@type":"Other"}`})
	if n := len(d.head.kids); n != 2 {
		t.Fatalf("JSON-LD scripts after a different value = %d, want 2", n)
	}
	hm.reset()
	if n := len(d.head.kids); n != 0 {
		t.Fatalf("head children after reset = %d, want 0", n)
	}
}
