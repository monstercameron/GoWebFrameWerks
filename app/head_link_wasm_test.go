//go:build js && wasm

package app

import (
	"context"
	"sort"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// headLinkDOM extends the head fake with getAttribute on every element, and
// records the attributes and their order for each <link> at the moment it is
// connected to head. A browser starts a preload fetch on that insertion, so
// the record shows what the browser would have seen.
type headLinkDOM struct {
	*bugfixIssue21DOM
	insertedAttrs [][]string
	insertedVals  []map[string]string
}

func newHeadLinkDOM(t *testing.T) *headLinkDOM {
	t.Helper()
	d := &headLinkDOM{bugfixIssue21DOM: bugfixIssue21NewDOM(t)}
	attach := func(el *bugfixIssue21El) {
		el.js.Set("getAttribute", d.fn(func(args []js.Value) any {
			v, ok := el.attr(args[0].String())
			if !ok {
				return js.Null()
			}
			return v
		}))
	}
	for _, el := range d.all {
		attach(el)
	}
	d.doc.Set("createElement", d.fn(func(args []js.Value) any {
		el := d.newEl(args[0].String())
		attach(el)
		return el.js
	}))
	d.head.js.Set("appendChild", d.fn(func(args []js.Value) any {
		if c := d.byJS(args[0]); c != nil {
			if c.tag == "link" {
				names := make([]string, 0, len(c.attrs))
				vals := make(map[string]string, len(c.attrs))
				for _, a := range c.attrs {
					names = append(names, a[0])
					vals[a[0]] = a[1]
				}
				d.insertedAttrs = append(d.insertedAttrs, names)
				d.insertedVals = append(d.insertedVals, vals)
			}
			d.appendKid(d.head, c)
		}
		return args[0]
	}))
	return d
}

// addSSR puts server-rendered head markup into the fake document, as the
// browser would hold it before hydration.
func (d *headLinkDOM) addSSR(t *testing.T, markup string) {
	t.Helper()
	for _, n := range bugfixIssue21Parse(markup) {
		d.add(n)
		attached := d.head.kids[len(d.head.kids)-1]
		attached.js.Set("getAttribute", d.fn(func(args []js.Value) any {
			v, ok := attached.attr(args[0].String())
			if !ok {
				return js.Null()
			}
			return v
		}))
	}
}

func (d *headLinkDOM) linkNodes() []*bugfixIssue21El {
	var out []*bugfixIssue21El
	for _, k := range d.head.kids {
		if k.tag == "link" {
			out = append(out, k)
		}
	}
	return out
}

func (d *headLinkDOM) metaNodes() []*bugfixIssue21El {
	var out []*bugfixIssue21El
	for _, k := range d.head.kids {
		if k.tag == "meta" {
			out = append(out, k)
		}
	}
	return out
}

// TestHeadLinkIsCompleteWhenConnected checks that every managed link carries
// its full attribute set when it is inserted, and that href is written last.
func TestHeadLinkIsCompleteWhenConnected(t *testing.T) {
	cases := []struct {
		name string
		dir  view.HeadDirective
		want map[string]string
	}{
		{
			name: "preload font with crossorigin and type",
			dir:  view.HeadDirective{Kind: "preload", Key: "/fonts/x.woff2", Value: "font\x00anonymous\x00font/woff2\x00"},
			want: map[string]string{"rel": "preload", "as": "font", "crossorigin": "anonymous", "type": "font/woff2", "href": "/fonts/x.woff2"},
		},
		{
			name: "preload with fetchpriority",
			dir:  view.HeadDirective{Kind: "preload", Key: "/a.css", Value: "style\x00\x00\x00high"},
			want: map[string]string{"rel": "preload", "as": "style", "fetchpriority": "high", "href": "/a.css"},
		},
		{
			name: "alternate",
			dir:  view.HeadDirective{Kind: "alternate", Key: "fr", Value: "/fr"},
			want: map[string]string{"rel": "alternate", "hreflang": "fr", "href": "/fr"},
		},
		{
			name: "canonical",
			dir:  view.HeadDirective{Kind: "canonical", Value: "https://example.test/a"},
			want: map[string]string{"rel": "canonical", "href": "https://example.test/a"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newHeadLinkDOM(t)
			hm := newHeadManager(&jsGlobals{doc: d.doc})
			hm.apply(context.Background(), tc.dir)
			if len(d.insertedAttrs) != 1 {
				t.Fatalf("inserted links = %d, want 1", len(d.insertedAttrs))
			}
			for k, want := range tc.want {
				if got := d.insertedVals[0][k]; got != want {
					t.Fatalf("attr %q at insertion got %q, want %q (attrs %v)", k, got, want, d.insertedAttrs[0])
				}
			}
			names := d.insertedAttrs[0]
			if last := names[len(names)-1]; last != "href" {
				t.Fatalf("href written at position %d of %v, want last", len(names)-1, names)
			}
		})
	}
}

// TestPreloadChangeReplacesConnectedLink checks that a preload whose
// crossorigin changes is replaced, not edited, and that an unchanged one is
// left alone.
func TestPreloadChangeReplacesConnectedLink(t *testing.T) {
	d := newHeadLinkDOM(t)
	hm := newHeadManager(&jsGlobals{doc: d.doc})
	first := view.HeadDirective{Kind: "preload", Key: "/fonts/x.woff2", Value: "font\x00\x00font/woff2\x00"}
	hm.apply(context.Background(), first)
	old := d.linkNodes()[0]

	hm.apply(context.Background(), first)
	if n := len(d.insertedAttrs); n != 1 {
		t.Fatalf("unchanged preload re-inserted: inserts=%d, want 1", n)
	}

	hm.apply(context.Background(), view.HeadDirective{Kind: "preload", Key: "/fonts/x.woff2", Value: "font\x00anonymous\x00font/woff2\x00"})
	links := d.linkNodes()
	if len(links) != 1 {
		t.Fatalf("preload links = %d, want 1", len(links))
	}
	if links[0] == old {
		t.Fatal("changed preload was mutated in place, want a replacement node")
	}
	if got, _ := links[0].attr("crossorigin"); got != "anonymous" {
		t.Fatalf("crossorigin got %q, want anonymous", got)
	}
	if d.insertedVals[len(d.insertedVals)-1]["crossorigin"] != "anonymous" {
		t.Fatal("replacement was connected without its crossorigin")
	}
}

// TestHeadLinkHydrationDoesNotDuplicate covers server-rendered link and meta
// tags. Hydration does not reset the head, so applying the same directives
// must reuse the server nodes, and a changed value must update them in place.
func TestHeadLinkHydrationDoesNotDuplicate(t *testing.T) {
	dirs := []view.HeadDirective{
		head.Link("icon", "/favicon.svg", head.WithLinkType("image/svg+xml"), head.WithLinkSizes("any")).(view.HeadDirective),
		head.Link("manifest", "/site.webmanifest").(view.HeadDirective),
		head.Link("alternate", "/feed.xml", head.WithLinkType("application/atom+xml"), head.WithLinkTitle("Blog")).(view.HeadDirective),
		head.MetaMedia("theme-color", "#ffffff", "(prefers-color-scheme: light)").(view.HeadDirective),
		head.MetaMedia("theme-color", "#000000", "(prefers-color-scheme: dark)").(view.HeadDirective),
		{Kind: "canonical", Value: "https://example.test/a"},
		{Kind: "preload", Key: "/fonts/x.woff2", Value: "font\x00anonymous\x00font/woff2\x00"},
	}
	ssr := bugfixIssue21SSR(dirs...)
	if !strings.Contains(ssr, `media="(prefers-color-scheme: dark)"`) {
		t.Fatalf("SSR markup missing dark theme-color: %s", ssr)
	}

	d := newHeadLinkDOM(t)
	d.addSSR(t, ssr)
	before := len(d.head.kids)
	hm := newHeadManager(&jsGlobals{doc: d.doc})
	for _, dir := range dirs {
		hm.apply(context.Background(), dir)
	}
	if n := len(d.head.kids); n != before {
		t.Fatalf("head children after hydration = %d, want %d (no duplicates)", n, before)
	}
	if n := len(d.insertedAttrs); n != 0 {
		t.Fatalf("hydration inserted %d links, want 0", n)
	}

	// A changed dark theme-color updates the server node, still one per media.
	hm.apply(context.Background(), head.MetaMedia("theme-color", "#111111", "(prefers-color-scheme: dark)").(view.HeadDirective))
	var dark []string
	for _, m := range d.metaNodes() {
		if v, _ := m.attr("media"); v == "(prefers-color-scheme: dark)" {
			c, _ := m.attr("content")
			dark = append(dark, c)
		}
	}
	if len(dark) != 1 || dark[0] != "#111111" {
		t.Fatalf("dark theme-color nodes = %v, want [#111111]", dark)
	}

	hm.reset()
	if n := len(d.head.kids); n != 0 {
		t.Fatalf("head children after reset = %d, want 0", n)
	}
}

// TestHeadLinkCodecMatchesHead pins the client decoders to the head encoding.
func TestHeadLinkCodecMatchesHead(t *testing.T) {
	d, ok := head.Link("apple-touch-icon", "/a.png", head.WithLinkType("image/png"),
		head.WithLinkTitle("T"), head.WithLinkHreflang("en"), head.WithLinkMedia("(min-width: 1px)"),
		head.WithLinkSizes("180x180")).(view.HeadDirective)
	if !ok {
		t.Fatal("head.Link did not return a view.HeadDirective")
	}
	rel, href := decodeHeadKeyPair(d.Key)
	if rel != "apple-touch-icon" || href != "/a.png" {
		t.Fatalf("decoded key got (%q,%q), want (apple-touch-icon,/a.png)", rel, href)
	}
	f := decodeHeadLinkValue(d.Value)
	want := [5]string{"image/png", "T", "en", "(min-width: 1px)", "180x180"}
	if f != want {
		t.Fatalf("decoded value got %q, want %q", f, want)
	}
	if !headLinkRelAllowed(rel) {
		t.Fatalf("client rejects rel %q that head.Link accepts", rel)
	}
}

// TestHeadLinkAlternateAndAlternateDirectiveKeepTheirNodes covers a head.Link
// with rel alternate and a hreflang, next to a head.Alternate for the same
// hreflang. Both are server-rendered; hydration must keep both nodes, and
// applying either directive again must not replace the other.
func TestHeadLinkAlternateAndAlternateDirectiveKeepTheirNodes(t *testing.T) {
	dirs := []view.HeadDirective{
		head.Link("alternate", "/feed.xml", head.WithLinkType("application/atom+xml"),
			head.WithLinkHreflang("en"), head.WithLinkTitle("Feed")).(view.HeadDirective),
		head.Alternate("en", "/en/").(view.HeadDirective),
	}
	d := newHeadLinkDOM(t)
	d.addSSR(t, bugfixIssue21SSR(dirs...))
	hm := newHeadManager(&jsGlobals{doc: d.doc})
	for range 2 {
		for _, dir := range dirs {
			hm.apply(context.Background(), dir)
		}
	}
	if n := len(d.insertedAttrs); n != 0 {
		t.Fatalf("hydration replaced %d alternate links, want 0", n)
	}
	var hrefs []string
	for _, l := range d.linkNodes() {
		if rel, _ := l.attr("rel"); rel != "alternate" {
			continue
		}
		href, _ := l.attr("href")
		hrefs = append(hrefs, href)
	}
	sort.Strings(hrefs)
	if want := "/en/ /feed.xml"; strings.Join(hrefs, " ") != want {
		t.Fatalf("alternate hrefs after hydration = %v, want %s", hrefs, want)
	}

	// A changed Alternate href (a route that moves the hreflang) must not
	// take the feed link with it.
	var feed *bugfixIssue21El
	for _, l := range d.linkNodes() {
		if href, _ := l.attr("href"); href == "/feed.xml" {
			feed = l
		}
	}
	if feed == nil {
		t.Fatal("feed link missing after hydration")
	}
	hm.apply(context.Background(), head.Alternate("en", "/fr/").(view.HeadDirective))
	if n := len(d.insertedAttrs); n != 1 {
		t.Fatalf("changed alternate inserted %d links, want 1", n)
	}
	var kept bool
	hrefs = hrefs[:0]
	for _, l := range d.linkNodes() {
		if l == feed {
			kept = true
		}
		href, _ := l.attr("href")
		hrefs = append(hrefs, href)
	}
	sort.Strings(hrefs)
	if !kept || strings.Join(hrefs, " ") != "/feed.xml /fr/" {
		t.Fatalf("links after changed alternate: kept feed=%v hrefs=%v, want feed kept and [/feed.xml /fr/]", kept, hrefs)
	}
}

// TestHeadLinkAndAlternateMountedOnClient applies the same two directives to
// an empty head, as a client-side navigation does. Both links must exist.
func TestHeadLinkAndAlternateMountedOnClient(t *testing.T) {
	d := newHeadLinkDOM(t)
	hm := newHeadManager(&jsGlobals{doc: d.doc})
	hm.apply(context.Background(), head.Link("alternate", "/feed.xml", head.WithLinkHreflang("en")).(view.HeadDirective))
	hm.apply(context.Background(), head.Alternate("en", "/en/").(view.HeadDirective))
	if n := len(d.linkNodes()); n != 2 {
		t.Fatalf("alternate links = %d, want 2 (feed and en)", n)
	}
	if n := len(d.insertedAttrs); n != 2 {
		t.Fatalf("inserted links = %d, want 2 (the Alternate must not replace the feed link)", n)
	}
}

// TestHeadMetaAndMetaMediaKeepTheirNodes checks that a plain theme-color meta
// does not take over the media-scoped one with the same name, whichever is
// mounted first.
func TestHeadMetaAndMetaMediaKeepTheirNodes(t *testing.T) {
	d := newHeadLinkDOM(t)
	hm := newHeadManager(&jsGlobals{doc: d.doc})
	hm.apply(context.Background(), head.MetaMedia("theme-color", "#000000", "(prefers-color-scheme: dark)").(view.HeadDirective))
	hm.apply(context.Background(), head.Meta("theme-color", "#ffffff").(view.HeadDirective))
	var dark, plain string
	for _, m := range d.metaNodes() {
		media, hasMedia := m.attr("media")
		content, _ := m.attr("content")
		switch {
		case hasMedia && media == "(prefers-color-scheme: dark)":
			dark = content
		case !hasMedia:
			plain = content
		}
	}
	if dark != "#000000" {
		t.Fatalf("dark theme-color content = %q, want #000000", dark)
	}
	if plain != "#ffffff" {
		t.Fatalf("plain theme-color content = %q, want #ffffff", plain)
	}
}
