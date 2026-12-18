package h_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func elemAttrs(el *view.ElementNode) map[string]string {
	out := make(map[string]string)
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Set {
			out[a.Name] = a.Value
		}
	}
	return out
}

func childElements(el *view.ElementNode) []*view.ElementNode {
	var out []*view.ElementNode
	for _, it := range el.Items {
		if c, ok := it.(*view.ElementNode); ok {
			out = append(out, c)
		}
	}
	return out
}

func TestImageDefaultsAndDecorativeAlt(t *testing.T) {
	node := h.Image("/img/banner.jpg", "")
	el, ok := node.(*view.ElementNode)
	if !ok || el.Tag != "img" {
		t.Fatalf("expected <img> node, got %T (%v)", node, node)
	}
	attrs := elemAttrs(el)
	if attrs["src"] != "/img/banner.jpg" {
		t.Fatalf("src = %q, want /img/banner.jpg", attrs["src"])
	}
	alt, hasAlt := attrs["alt"]
	if !hasAlt || alt != "" {
		t.Fatalf("expected explicit empty alt attribute, got hasAlt=%v alt=%q", hasAlt, alt)
	}
	if attrs["loading"] != "lazy" {
		t.Fatalf("loading = %q, want lazy", attrs["loading"])
	}
	if attrs["decoding"] != "async" {
		t.Fatalf("decoding = %q, want async", attrs["decoding"])
	}
	if _, hasFP := attrs["fetchpriority"]; hasFP {
		t.Fatalf("unexpected fetchpriority on default image: %q", attrs["fetchpriority"])
	}
	if _, hasStyle := attrs["style"]; hasStyle {
		t.Fatalf("inline style must never be emitted")
	}
}

func TestImageSizePrioritySizesWidthsAndItems(t *testing.T) {
	node := h.Image(
		"/img/hero.jpg?v=2#top",
		"Hero banner",
		h.ImageSize(1200, 630),
		h.ImageSize(0, -5), // ignored
		h.ImageSizes("(max-width: 768px) 100vw, 1200px"),
		h.ImageWidths(320, 640, 320, 0, -10, 1280),
		h.ImagePriority(),
		h.ImageItems(h.ID("hero-img"), h.TestID("hero"), h.Attr("class", "rounded")),
	)
	el := node.(*view.ElementNode)
	attrs := elemAttrs(el)

	if attrs["width"] != "1200" || attrs["height"] != "630" {
		t.Fatalf("size attrs = %sx%s, want 1200x630", attrs["width"], attrs["height"])
	}
	if attrs["loading"] != "eager" || attrs["decoding"] != "sync" || attrs["fetchpriority"] != "high" {
		t.Fatalf("priority attrs mismatch: %+v", attrs)
	}
	if attrs["sizes"] != "(max-width: 768px) 100vw, 1200px" {
		t.Fatalf("sizes = %q", attrs["sizes"])
	}
	wantSrcset := "/img/hero-320w.jpg?v=2#top 320w, /img/hero-640w.jpg?v=2#top 640w, /img/hero-1280w.jpg?v=2#top 1280w"
	if attrs["srcset"] != wantSrcset {
		t.Fatalf("srcset = %q\nwant   = %q", attrs["srcset"], wantSrcset)
	}
	if attrs["id"] != "hero-img" || attrs["data-testid"] != "hero" || attrs["class"] != "rounded" {
		t.Fatalf("forwarded items missing: %+v", attrs)
	}
}

func TestImageFormatsPictureAndCustomFormatter(t *testing.T) {
	node := h.Image(
		"/media/photo.png",
		"Sample photo",
		h.ImageSize(800, 600),
		h.ImageWidths(400, 800),
		h.ImageFormats("avif", ".WEBP", "avif", "bad/fmt!"),
		h.ImageSizes("100vw"),
		h.ImageURLFormatter(func(src string, width int, format string) string {
			ext := format
			if ext == "" {
				ext = "png"
			}
			return "https://cdn.example.com" + strings.TrimSuffix(src, ".png") + "?w=" + strconv.Itoa(width) + "&fm=" + ext
		}),
	)

	pic, ok := node.(*view.ElementNode)
	if !ok || pic.Tag != "picture" {
		t.Fatalf("expected <picture>, got %T (%v)", node, node)
	}
	children := childElements(pic)
	if len(children) != 3 {
		t.Fatalf("expected 2 <source> + 1 <img>, got %d children", len(children))
	}

	s0 := elemAttrs(children[0])
	if children[0].Tag != "source" || s0["type"] != "image/avif" {
		t.Fatalf("source[0] = <%s> %+v", children[0].Tag, s0)
	}
	wantAvif := "https://cdn.example.com/media/photo?w=400&fm=avif 400w, https://cdn.example.com/media/photo?w=800&fm=avif 800w"
	if s0["srcset"] != wantAvif {
		t.Fatalf("avif srcset = %q, want %q", s0["srcset"], wantAvif)
	}
	if s0["sizes"] != "100vw" {
		t.Fatalf("avif sizes = %q, want 100vw", s0["sizes"])
	}

	s1 := elemAttrs(children[1])
	if children[1].Tag != "source" || s1["type"] != "image/webp" {
		t.Fatalf("source[1] = <%s> %+v", children[1].Tag, s1)
	}

	img := children[2]
	if img.Tag != "img" {
		t.Fatalf("last child = <%s>, want <img>", img.Tag)
	}
	imgAttrs := elemAttrs(img)
	if imgAttrs["alt"] != "Sample photo" {
		t.Fatalf("img alt = %q", imgAttrs["alt"])
	}
	wantImgSrcset := "https://cdn.example.com/media/photo?w=400&fm=png 400w, https://cdn.example.com/media/photo?w=800&fm=png 800w"
	if imgAttrs["srcset"] != wantImgSrcset {
		t.Fatalf("img srcset = %q, want %q", imgAttrs["srcset"], wantImgSrcset)
	}
}

func TestImageFormatsWithoutWidths(t *testing.T) {
	node := h.Image("/img/card.jpg", "Card", h.ImageFormats("avif", "webp"))
	pic := node.(*view.ElementNode)
	if pic.Tag != "picture" {
		t.Fatalf("expected <picture>, got <%s>", pic.Tag)
	}
	children := childElements(pic)
	if len(children) != 3 {
		t.Fatalf("expected 3 children, got %d", len(children))
	}
	if got := elemAttrs(children[0])["srcset"]; got != "/img/card.avif" {
		t.Fatalf("avif srcset = %q, want /img/card.avif", got)
	}
	if got := elemAttrs(children[1])["srcset"]; got != "/img/card.webp" {
		t.Fatalf("webp srcset = %q, want /img/card.webp", got)
	}
}

func TestImageSanitizesURLAndBlurPlaceholder(t *testing.T) {
	// Unsafe src must be replaced with about:blank and not generate bogus <source> tags.
	unsafe := h.Image(
		"javascript:alert(1)",
		"Unsafe",
		h.ImageWidths(320),
		h.ImageFormats("avif"),
	).(*view.ElementNode)
	if unsafe.Tag != "img" {
		t.Fatalf("unsafe src should not emit <picture>, got <%s>", unsafe.Tag)
	}
	attrs := elemAttrs(unsafe)
	if attrs["src"] != "about:blank" {
		t.Fatalf("unsafe src = %q, want about:blank", attrs["src"])
	}
	if _, hasSrcset := attrs["srcset"]; hasSrcset {
		t.Fatalf("unsafe src should not emit srcset")
	}

	// Formatter returning javascript: must be dropped from srcset/sources.
	badFmt := h.Image(
		"/img/safe.jpg",
		"Safe",
		h.ImageWidths(320),
		h.ImageFormats("avif"),
		h.ImageURLFormatter(func(string, int, string) string { return "javascript:evil()" }),
	).(*view.ElementNode)
	if badFmt.Tag != "img" {
		t.Fatalf("expected fallback to <img> when all source candidates are unsafe")
	}
	if _, hasSrcset := elemAttrs(badFmt)["srcset"]; hasSrcset {
		t.Fatalf("unsafe formatter candidate should be stripped from srcset")
	}

	// Valid data:image/ blur placeholder.
	validBlur := "data:image/png;base64,iVBORw0KGgo="
	okImg := h.Image("/img/ok.jpg", "Ok", h.ImageBlurPlaceholder(validBlur)).(*view.ElementNode)
	okAttrs := elemAttrs(okImg)
	if okAttrs["data-fw-blur"] != validBlur {
		t.Fatalf("data-fw-blur = %q, want %q", okAttrs["data-fw-blur"], validBlur)
	}
	if _, hasStyle := okAttrs["style"]; hasStyle {
		t.Fatalf("blur placeholder must not emit inline style")
	}

	// Rejected blur placeholders.
	badBlurs := []string{
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"data:application/octet-stream;base64,AAAA",
		"data:image/;base64,AAAA",
		"data:image/png",
		"data:image/png\n;base64,AAAA",
		"https://example.com/blur.png",
		"",
	}
	for _, b := range badBlurs {
		n := h.Image("/img/ok.jpg", "Ok", h.ImageBlurPlaceholder(b)).(*view.ElementNode)
		if _, hasBlur := elemAttrs(n)["data-fw-blur"]; hasBlur {
			t.Errorf("expected blur placeholder %q to be rejected", b)
		}
	}
}
