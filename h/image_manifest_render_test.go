package h_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestImageFallbackSortsVariantsByWidth checks that a manifest listing the
// widest variant first still yields an ascending srcset, because the markup
// builder sorts each format by width itself.
func TestImageFallbackSortsVariantsByWidth(t *testing.T) {
	data := `{"schemaVersion":1,"entries":[{"source":"img/p.jpg","width":1280,"height":720,"variants":[
	  {"format":"jpeg","width":1920,"height":1080,"file":"images/p-1920.jpg","bytes":3},
	  {"format":"jpeg","width":640,"height":360,"file":"images/p-640.jpg","bytes":1},
	  {"format":"jpeg","width":1280,"height":720,"file":"images/p-1280.jpg","bytes":2},
	  {"format":"webp","width":1920,"height":1080,"file":"images/p-1920.webp","bytes":3},
	  {"format":"webp","width":640,"height":360,"file":"images/p-640.webp","bytes":1}]}]}`
	m := mustParseManifest(t, data)
	el := h.Image("img/p.jpg", "p", h.ImageFallback(m)).(*view.ElementNode)
	if el.Tag != "picture" {
		t.Fatalf("tag = %s, want picture", el.Tag)
	}
	kids := childElements(el)
	if len(kids) != 2 {
		t.Fatalf("picture children = %d, want a webp source and the img", len(kids))
	}
	wantWebp := "/images/p-640.webp 640w, /images/p-1920.webp 1920w"
	if got := elemAttrs(kids[0])["srcset"]; got != wantWebp {
		t.Fatalf("webp srcset = %q, want %q", got, wantWebp)
	}
	wantJPEG := "/images/p-640.jpg 640w, /images/p-1280.jpg 1280w, /images/p-1920.jpg 1920w"
	if got := elemAttrs(kids[1])["srcset"]; got != wantJPEG {
		t.Fatalf("img srcset = %q, want %q", got, wantJPEG)
	}
	if src := elemAttrs(kids[1])["src"]; src != "/images/p-1280.jpg" {
		t.Fatalf("img src = %q, want the 1280w file that matches the intrinsic width", src)
	}
}

// TestImageFallbackWithoutFullWidthVariantStaysPlain checks that the picture is
// not built when the universal file at the intrinsic width is missing, so the
// plain img keeps its own src instead of a picture without a fallback.
func TestImageFallbackWithoutFullWidthVariantStaysPlain(t *testing.T) {
	data := `{"schemaVersion":1,"entries":[{"source":"img/q.jpg","width":1920,"height":1080,"variants":[
	  {"format":"avif","width":1920,"height":1080,"file":"images/q.avif","bytes":1},
	  {"format":"jpeg","width":640,"height":360,"file":"images/q-640.jpg","bytes":1}]}]}`
	m := mustParseManifest(t, data)
	el := h.Image("img/q.jpg", "q", h.ImageFallback(m)).(*view.ElementNode)
	if el.Tag != "img" {
		t.Fatalf("tag = %s, want a plain img", el.Tag)
	}
	if src := elemAttrs(el)["src"]; src != "img/q.jpg" {
		t.Fatalf("src = %q, want the source unchanged when no manifest file is used", src)
	}
	if _, ok := elemAttrs(el)["srcset"]; ok {
		t.Fatalf("plain img got a srcset from the manifest: %v", elemAttrs(el))
	}
}

// TestImageFallbackBlurAndEmptyFormat checks the blur placeholder attribute,
// including an embedded control byte that must be refused, and that an empty
// format name is skipped rather than becoming a <source>.
func TestImageFallbackBlurAndEmptyFormat(t *testing.T) {
	blur := "data:image/jpeg;base64,/9j/AA=="
	el := h.Image("/a.jpg", "a", h.ImageBlurPlaceholder(blur)).(*view.ElementNode)
	if got := elemAttrs(el)["data-fw-blur"]; got != blur {
		t.Fatalf("data-fw-blur = %q, want %q", got, blur)
	}
	for _, bad := range []string{"javascript:alert(1)", "data:text/html;base64,AAAA", "data:image/png;base64,AA\x01BB"} {
		el := h.Image("/a.jpg", "a", h.ImageBlurPlaceholder(bad)).(*view.ElementNode)
		if _, ok := elemAttrs(el)["data-fw-blur"]; ok {
			t.Fatalf("blur placeholder %q was accepted", bad)
		}
	}

	// The blur attribute also reaches the img inside a manifest picture.
	m := mustParseManifest(t, heroManifest)
	pictured := h.Image("img/hero.jpg", "hero", h.ImageFallback(m), h.ImageBlurPlaceholder(blur)).(*view.ElementNode)
	if pictured.Tag != "picture" {
		t.Fatalf("tag = %s, want picture", pictured.Tag)
	}
	imgs := childElements(pictured)
	if got := elemAttrs(imgs[len(imgs)-1])["data-fw-blur"]; got != blur {
		t.Fatalf("picture img data-fw-blur = %q, want %q", got, blur)
	}

	pic := h.Image("/a.jpg", "a", h.ImageFormats("", "webp"), h.ImageWidths(320, 640))
	if el, ok := pic.(*view.ElementNode); ok && el.Tag == "picture" {
		for _, kid := range childElements(el) {
			if strings.TrimSpace(elemAttrs(kid)["type"]) == "" && kid.Tag == "source" {
				t.Fatalf("empty format produced a source with no type: %v", elemAttrs(kid))
			}
		}
	}
}
