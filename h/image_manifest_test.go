package h_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

const heroManifest = `{
  "schemaVersion": 1,
  "entries": [
    {
      "source": "img/hero.jpg",
      "width": 1920,
      "height": 1080,
      "alpha": false,
      "variants": [
        {"format": "avif", "width": 640, "height": 360, "file": "images/img/hero-640w.aaaaaaaaaaaa.avif", "bytes": 900},
        {"format": "avif", "width": 1920, "height": 1080, "file": "images/img/hero-1920w.bbbbbbbbbbbb.avif", "bytes": 4000},
        {"format": "webp", "width": 640, "height": 360, "file": "images/img/hero-640w.cccccccccccc.webp", "bytes": 1100},
        {"format": "webp", "width": 1920, "height": 1080, "file": "images/img/hero-1920w.dddddddddddd.webp", "bytes": 5000},
        {"format": "jpeg", "width": 640, "height": 360, "file": "images/img/hero-640w.eeeeeeeeeeee.jpg", "bytes": 1500},
        {"format": "jpeg", "width": 1920, "height": 1080, "file": "images/img/hero-1920w.ffffffffffff.jpg", "bytes": 6000}
      ]
    },
    {
      "source": "img/logo.png",
      "width": 300,
      "height": 100,
      "alpha": true,
      "variants": [
        {"format": "png", "width": 300, "height": 100, "file": "images/img/logo-300w.111111111111.png", "bytes": 800}
      ]
    }
  ]
}`

func mustParseManifest(t *testing.T, data string) *h.ImageManifest {
	t.Helper()
	m, err := h.ParseImageManifest([]byte(data))
	if err != nil {
		t.Fatalf("ParseImageManifest: %v", err)
	}
	return m
}

func manifestErrCode(err error) errcode.Code {
	var fe *errcode.Error
	if errors.As(err, &fe) {
		return fe.Code
	}
	return ""
}

func TestParseImageManifestReadsEntries(t *testing.T) {
	m := mustParseManifest(t, heroManifest)
	entries := m.Entries()
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	hero, ok := m.Lookup("img/hero.jpg")
	if !ok {
		t.Fatal("Lookup(img/hero.jpg) found nothing")
	}
	if hero.Width != 1920 || hero.Height != 1080 || hero.Alpha {
		t.Fatalf("hero size/alpha = %dx%d alpha=%v, want 1920x1080 false", hero.Width, hero.Height, hero.Alpha)
	}
	if len(hero.Variants) != 6 {
		t.Fatalf("hero variants = %d, want 6", len(hero.Variants))
	}
	if v := hero.Variants[0]; v.Format != "avif" || v.Width != 640 || v.Bytes != 900 || v.File != "images/img/hero-640w.aaaaaaaaaaaa.avif" {
		t.Fatalf("first variant = %+v", v)
	}
	if logo, _ := m.Lookup("/img/logo.png?v=2"); !logo.Alpha {
		t.Fatal("logo should report alpha")
	}
}

func TestImageManifestLookupNormalisesPath(t *testing.T) {
	m := mustParseManifest(t, heroManifest)
	for _, src := range []string{"img/hero.jpg", "/img/hero.jpg", "/img/hero.jpg?w=1#top"} {
		if _, ok := m.Lookup(src); !ok {
			t.Errorf("Lookup(%q) found nothing", src)
		}
	}
	for _, src := range []string{"img/missing.jpg", "https://cdn.example.com/img/hero.jpg", ""} {
		if _, ok := m.Lookup(src); ok {
			t.Errorf("Lookup(%q) found an entry", src)
		}
	}
	var nilManifest *h.ImageManifest
	if _, ok := nilManifest.Lookup("img/hero.jpg"); ok {
		t.Fatal("nil manifest must find nothing")
	}
	if got := nilManifest.Entries(); got != nil {
		t.Fatalf("nil manifest Entries = %v, want nil", got)
	}
}

func TestParseImageManifestRejectsBadInput(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{"not json", `{`},
		{"trailing data", `{"schemaVersion":1,"entries":[]} x`},
		{"invalid utf8", "{\"schemaVersion\":1,\"entries\":[],\"x\":\"\xff\"}"},
		{"array root", `[]`},
		{"wrong schema", `{"schemaVersion":2,"entries":[]}`},
		{"missing entries", `{"schemaVersion":1}`},
		{"entry not object", `{"schemaVersion":1,"entries":[1]}`},
		{"duplicate source", `{"schemaVersion":1,"entries":[` +
			`{"source":"a.jpg","width":1,"height":1,"variants":[]},` +
			`{"source":"a.jpg","width":1,"height":1,"variants":[]}]}`},
		{"absolute source", `{"schemaVersion":1,"entries":[{"source":"/etc/a.jpg","width":1,"height":1,"variants":[]}]}`},
		{"traversing source", `{"schemaVersion":1,"entries":[{"source":"../a.jpg","width":1,"height":1,"variants":[]}]}`},
		{"backslash source", `{"schemaVersion":1,"entries":[{"source":"a\\b.jpg","width":1,"height":1,"variants":[]}]}`},
		{"control byte source", `{"schemaVersion":1,"entries":[{"source":"a\u0001.jpg","width":1,"height":1,"variants":[]}]}`},
		{"zero width", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":0,"height":1,"variants":[]}]}`},
		{"fractional width", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1.5,"height":1,"variants":[]}]}`},
		{"missing variants", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1,"height":1}]}`},
		{"unknown format", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1,"height":1,"variants":[{"format":"gif","width":1,"height":1,"file":"x.gif"}]}]}`},
		{"unsafe variant file", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1,"height":1,"variants":[{"format":"jpeg","width":1,"height":1,"file":"../x.jpg"}]}]}`},
		{"variant not object", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1,"height":1,"variants":[false]}]}`},
		{"bad number", `{"schemaVersion":1,"entries":[],"n":01}`},
		{"bad escape", `{"schemaVersion":1,"entries":[],"n":"\q"}`},
		{"unterminated string", `{"schemaVersion":1,"entries":[],"n":"abc`},
		{"too deep", strings.Repeat("[", 80) + strings.Repeat("]", 80)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := h.ParseImageManifest([]byte(tc.data))
			if err == nil {
				t.Fatalf("ParseImageManifest accepted %q: %v", tc.data, m.Entries())
			}
			if code := manifestErrCode(err); code != errcode.ImageManifest {
				t.Fatalf("error code = %q, want %q (err=%v)", code, errcode.ImageManifest, err)
			}
		})
	}
}

func TestParseImageManifestIgnoresUnknownKeysAndDecodesEscapes(t *testing.T) {
	data := `{"schemaVersion":1,"generator":{"name":"x","n":[1,2.5e3,true,null]},
	  "entries":[{"source":"img/caf\u00e9 \ud83d\ude00.jpg","width":10,"height":5,"extra":"y","variants":[
	  {"format":"jpeg","width":10,"height":5,"file":"images/img/caf\u00e9.jpg","bytes":1}]}]}`
	m := mustParseManifest(t, data)
	if _, ok := m.Lookup("img/caf\u00e9 \U0001F600.jpg"); !ok {
		t.Fatal("source with \\u escapes and a surrogate pair did not round-trip")
	}
}

func TestImageEntryNegotiate(t *testing.T) {
	m := mustParseManifest(t, heroManifest)
	hero, _ := m.Lookup("img/hero.jpg")
	logo, _ := m.Lookup("img/logo.png")

	tests := []struct {
		name   string
		entry  h.ImageEntry
		accept string
		width  int
		want   string
	}{
		{"avif preferred", hero, "image/avif,image/webp,image/*;q=0.8", 1000, "images/img/hero-1920w.bbbbbbbbbbbb.avif"},
		{"avif small width", hero, "image/avif,*/*", 300, "images/img/hero-640w.aaaaaaaaaaaa.avif"},
		{"webp when no avif", hero, "image/webp,*/*;q=0.1", 640, "images/img/hero-640w.cccccccccccc.webp"},
		{"avif refused by q=0", hero, "image/avif;q=0.0, image/webp", 640, "images/img/hero-640w.cccccccccccc.webp"},
		{"universal jpeg", hero, "text/html", 2000, "images/img/hero-1920w.ffffffffffff.jpg"},
		{"alpha uses png", logo, "image/avif", 100, "images/img/logo-300w.111111111111.png"},
		{"width larger than all", hero, "", 4000, "images/img/hero-1920w.ffffffffffff.jpg"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, ok := tc.entry.Negotiate(tc.accept, tc.width)
			if !ok {
				t.Fatalf("Negotiate(%q, %d) found nothing", tc.accept, tc.width)
			}
			if v.File != tc.want {
				t.Fatalf("Negotiate(%q, %d) = %q, want %q", tc.accept, tc.width, v.File, tc.want)
			}
		})
	}
	if _, ok := (h.ImageEntry{}).Negotiate("image/avif", 10); ok {
		t.Fatal("an entry without variants must negotiate nothing")
	}
}

func TestImageFallbackRendersPictureFromManifest(t *testing.T) {
	m := mustParseManifest(t, heroManifest)
	node := h.Image("/img/hero.jpg", "Hero", h.ImageFallback(m), h.ImageSizes("100vw"), h.ImageAboveFold(0))
	pic, ok := node.(*view.ElementNode)
	if !ok || pic.Tag != "picture" {
		t.Fatalf("expected <picture>, got %#v", node)
	}
	kids := childElements(pic)
	if len(kids) != 3 {
		t.Fatalf("picture children = %d, want 3 (avif source, webp source, img)", len(kids))
	}
	avif, webp, img := kids[0], kids[1], kids[2]
	if avif.Tag != "source" || elemAttrs(avif)["type"] != "image/avif" {
		t.Fatalf("first child = %s %v, want avif source", avif.Tag, elemAttrs(avif))
	}
	wantAvif := "/images/img/hero-640w.aaaaaaaaaaaa.avif 640w, /images/img/hero-1920w.bbbbbbbbbbbb.avif 1920w"
	if got := elemAttrs(avif)["srcset"]; got != wantAvif {
		t.Fatalf("avif srcset = %q, want %q", got, wantAvif)
	}
	if elemAttrs(avif)["sizes"] != "100vw" {
		t.Fatalf("avif sizes = %q, want 100vw", elemAttrs(avif)["sizes"])
	}
	if elemAttrs(webp)["type"] != "image/webp" {
		t.Fatalf("second child type = %q, want image/webp", elemAttrs(webp)["type"])
	}
	if img.Tag != "img" {
		t.Fatalf("last child = %s, want img", img.Tag)
	}
	attrs := elemAttrs(img)
	if attrs["src"] != "/images/img/hero-1920w.ffffffffffff.jpg" {
		t.Fatalf("img src = %q, want the full-width jpeg", attrs["src"])
	}
	if attrs["width"] != "1920" || attrs["height"] != "1080" {
		t.Fatalf("width/height = %s/%s, want intrinsic 1920/1080", attrs["width"], attrs["height"])
	}
	if attrs["loading"] != "eager" || attrs["fetchpriority"] != "high" || attrs["decoding"] != "async" {
		t.Fatalf("priority attrs lost: %v", attrs)
	}
	if !strings.Contains(attrs["srcset"], "/images/img/hero-640w.eeeeeeeeeeee.jpg 640w") {
		t.Fatalf("img srcset = %q, want the jpeg widths", attrs["srcset"])
	}
}

func TestImageFallbackSizeOverrideAndAlphaFallback(t *testing.T) {
	m := mustParseManifest(t, heroManifest)
	node := h.Image("img/logo.png", "Logo", h.ImageFallback(m), h.ImageSize(150, 50))
	el := node.(*view.ElementNode)
	if el.Tag != "img" {
		t.Fatalf("logo has no modern variant, want a plain <img>, got %s", el.Tag)
	}
	attrs := elemAttrs(el)
	if attrs["src"] != "/images/img/logo-300w.111111111111.png" {
		t.Fatalf("src = %q, want the universal png from the manifest", attrs["src"])
	}
	if attrs["width"] != "150" || attrs["height"] != "50" {
		t.Fatalf("ImageSize must win over the intrinsic size, got %s/%s", attrs["width"], attrs["height"])
	}
}

func TestImageFallbackUnlistedAndNilManifestStayPlain(t *testing.T) {
	m := mustParseManifest(t, heroManifest)
	for _, node := range []h.Node{
		h.Image("/img/unknown.jpg", "x", h.ImageFallback(m)),
		h.Image("/img/hero.jpg", "x", h.ImageFallback(nil)),
		h.Image("/img/hero.jpg", "x"),
	} {
		el, ok := node.(*view.ElementNode)
		if !ok || el.Tag != "img" {
			t.Fatalf("expected a plain <img>, got %#v", node)
		}
	}
}

func TestImageFallbackDropsUnsafeVariantNames(t *testing.T) {
	// A file name with a comma must be escaped inside srcset so it names one file.
	data := `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":20,"height":10,"variants":[
	  {"format":"jpeg","width":20,"height":10,"file":"images/a, b.jpg","bytes":1}]}]}`
	m := mustParseManifest(t, data)
	el := h.Image("a.jpg", "", h.ImageFallback(m)).(*view.ElementNode)
	srcset := elemAttrs(el)["srcset"]
	if strings.Count(srcset, ",") != 0 || !strings.Contains(srcset, "a%2C%20b.jpg 20w") {
		t.Fatalf("srcset = %q, want the comma and space percent-encoded", srcset)
	}
}
