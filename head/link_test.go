package head

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func collectOne(items ...view.Item) *Collector {
	c := NewCollector()
	for _, it := range items {
		if d, ok := it.(view.HeadDirective); ok {
			c.Add(d)
		}
	}
	return c
}

func TestLinkRenderHTML(t *testing.T) {
	cases := []struct {
		name  string
		items []view.Item
		want  string
	}{
		{
			name:  "svg icon with type and sizes",
			items: []view.Item{Link("icon", "/favicon.svg", WithLinkType("image/svg+xml"), WithLinkSizes("any"))},
			want:  `<link rel="icon" href="/favicon.svg" type="image/svg+xml" sizes="any" data-fw-head data-fw-link>`,
		},
		{
			name:  "feed autodiscovery keeps type and title",
			items: []view.Item{Link("alternate", "/feed.xml", WithLinkType("application/atom+xml"), WithLinkTitle("Blog"))},
			want:  `<link rel="alternate" href="/feed.xml" type="application/atom+xml" title="Blog" data-fw-head data-fw-link>`,
		},
		{
			name:  "rel is lower-cased and trimmed",
			items: []view.Item{Link("  Apple-Touch-Icon ", "/apple.png")},
			want:  `<link rel="apple-touch-icon" href="/apple.png" data-fw-head data-fw-link>`,
		},
		{
			name:  "media and hreflang",
			items: []view.Item{Link("icon", "/dark.svg", WithLinkMedia("(prefers-color-scheme: dark)"), WithLinkHreflang("en"))},
			want:  `<link rel="icon" href="/dark.svg" hreflang="en" media="(prefers-color-scheme: dark)" data-fw-head data-fw-link>`,
		},
		{
			name:  "unlisted rel is dropped",
			items: []view.Item{Link("stylesheet", "/site.css"), Link("canonical", "/x")},
			want:  "",
		},
		{
			name:  "javascript href is dropped",
			items: []view.Item{Link("icon", "javascript:alert(1)")},
			want:  "",
		},
		{
			name:  "empty href is dropped",
			items: []view.Item{Link("manifest", "")},
			want:  "",
		},
		{
			name:  "attribute values are escaped",
			items: []view.Item{Link("author", "/about", WithLinkTitle(`"x" <b>`))},
			want:  `<link rel="author" href="/about" title="&#34;x&#34; &lt;b&gt;" data-fw-head data-fw-link>`,
		},
		{
			name: "same rel and href dedupe, later attributes win",
			items: []view.Item{
				Link("icon", "/i.svg", WithLinkType("image/png")),
				Link("icon", "/i.svg", WithLinkType("image/svg+xml")),
			},
			want: `<link rel="icon" href="/i.svg" type="image/svg+xml" data-fw-head data-fw-link>`,
		},
		{
			name: "same href under a different rel stays separate",
			items: []view.Item{
				Link("icon", "/a"),
				Link("manifest", "/a"),
			},
			want: `<link rel="icon" href="/a" data-fw-head data-fw-link><link rel="manifest" href="/a" data-fw-head data-fw-link>`,
		},
		{
			name: "NUL bytes cannot forge a field separator",
			items: []view.Item{
				Link("icon", "/n.svg", WithLinkType("image/svg\x00+xml"), WithLinkTitle("a\x00b")),
			},
			want: `<link rel="icon" href="/n.svg" type="image/svg+xml" title="ab" data-fw-head data-fw-link>`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := collectOne(tc.items...).RenderHTML()
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLinkHandBuiltDirectiveIsChecked(t *testing.T) {
	c := NewCollector()
	c.Add(view.HeadDirective{Kind: "link", Key: "stylesheet\x00/site.css"})
	c.Add(view.HeadDirective{Kind: "link", Key: "icon\x00javascript:alert(1)"})
	if got := c.RenderHTML(); got != "" {
		t.Fatalf("got %q, want no link tags", got)
	}
}

func TestMetaMediaCoexist(t *testing.T) {
	c := collectOne(
		MetaMedia("theme-color", "#ffffff", "(prefers-color-scheme: light)"),
		MetaMedia("theme-color", "#000000", "(prefers-color-scheme: dark)"),
	)
	want := `<meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)" data-fw-head>` +
		`<meta name="theme-color" content="#000000" media="(prefers-color-scheme: dark)" data-fw-head>`
	if got := c.RenderHTML(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMetaMediaEmptyMediaIsPlainMeta(t *testing.T) {
	c := collectOne(Meta("theme-color", "#111111"), MetaMedia("theme-color", "#222222", ""))
	got := c.RenderHTML()
	if strings.Contains(got, "media=") {
		t.Fatalf("got %q, want no media attribute", got)
	}
	if want := `<meta name="theme-color" content="#222222" data-fw-head>`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMetaMediaDeepestWins(t *testing.T) {
	c := collectOne(
		MetaMedia("theme-color", "#aaaaaa", "(min-width: 1px)"),
		MetaMedia("theme-color", "#bbbbbb", "(min-width: 1px)"),
	)
	got := c.RenderHTML()
	if strings.Count(got, "<meta") != 1 || !strings.Contains(got, `content="#bbbbbb"`) {
		t.Fatalf("got %q, want one tag with the later content", got)
	}
}

func TestLinkAndMetaMediaInSnapshot(t *testing.T) {
	c := collectOne(
		Link("feed", "/feed.xml"),
		Link("icon", "/favicon.svg", WithLinkType("image/svg+xml")),
		MetaMedia("theme-color", "#000000", "(prefers-color-scheme: dark)"),
	)
	snap := c.Snapshot()
	if len(snap.Links) != 1 || snap.Links[0] != (LinkTag{Rel: "icon", Href: "/favicon.svg", Type: "image/svg+xml"}) {
		t.Fatalf("Snapshot.Links=%+v, want the icon only", snap.Links)
	}
	if len(snap.MetaMedia) != 1 || snap.MetaMedia[0] != (MetaMediaTag{Name: "theme-color", Content: "#000000", Media: "(prefers-color-scheme: dark)"}) {
		t.Fatalf("Snapshot.MetaMedia=%+v, want the dark theme-color", snap.MetaMedia)
	}
}
