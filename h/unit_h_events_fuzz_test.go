//go:build !js || !wasm

package h

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func FuzzParseBindInputs(f *testing.F) {
	seeds := []string{
		"", " ", "0", "-0", "42", "-17", "+9", "1.", "1. ", "-0.",
		"3.14159", "1e-3", "1e309", "NaN", "Inf", "-Inf", "Infinity",
		"abc", "12px", "99999999999999999999999999", "\x00", "\xff\xfe", "\u202842",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		if iv, ok := parseIntInput(s); ok {
			round, rok := parseIntInput(strconv.Itoa(iv))
			if !rok || round != iv {
				t.Fatalf("parseIntInput round-trip failed for %q -> %d -> (%d, %v)", s, iv, round, rok)
			}
		}

		if fv, ok := parseFloatInput(s); ok {
			if math.IsNaN(fv) || math.IsInf(fv, 0) {
				t.Fatalf("parseFloatInput(%q) returned non-finite %v", s, fv)
			}
			formatted := strconv.FormatFloat(fv, 'f', -1, 64)
			if rf, rok := parseFloatInput(formatted); !rok || math.Float64bits(rf) != math.Float64bits(fv) {
				t.Fatalf("parseFloatInput round-trip failed for %q -> %v (%q) -> (%v, %v)", s, fv, formatted, rf, rok)
			}
		}

		if nv, ok := parseNumberInput(s); ok {
			if math.IsNaN(nv) || math.IsInf(nv, 0) {
				t.Fatalf("parseNumberInput(%q) returned non-finite %v", s, nv)
			}
			if strings.HasSuffix(strings.TrimSpace(s), ".") {
				t.Fatalf("parseNumberInput(%q) accepted trailing dot", s)
			}
		}
	})
}

func FuzzImageSanitization(f *testing.F) {
	seeds := []struct {
		src    string
		format string
		blur   string
	}{
		{"/img/hero.jpg", "avif", "data:image/png;base64,AAAA"},
		{"javascript:alert(1)", ".WEBP", "javascript:alert(1)"},
		{"vbscript:msgbox(1)", "svg", "DATA:IMAGE/WEBP;base64,AA"},
		{"/v1.2/banner?a=1#b", "bad/fmt!", "data:image/png\n;base64,AA"},
		{"", "..", "data:image/;base64,AA"},
		{"</script>", "jpeg", "data:text/html,<script>"},
		{"/a.png", "heic", "  \t data:image/gif;base64,R0lGOD \r\n"},
	}
	for _, s := range seeds {
		f.Add(s.src, s.format, s.blur)
	}

	f.Fuzz(func(t *testing.T, src, format, blur string) {
		norm := normalizeImageFormat(format)
		if !strings.HasPrefix(norm, ".") {
			if norm2 := normalizeImageFormat(norm); norm2 != norm {
				t.Fatalf("normalizeImageFormat not idempotent: %q -> %q -> %q", format, norm, norm2)
			}
		}

		if safeBlur, ok := sanitizeImageDataURL(blur); ok {
			if !strings.HasPrefix(strings.ToLower(safeBlur), "data:image/") {
				t.Fatalf("sanitizeImageDataURL(%q) accepted non-image URI %q", blur, safeBlur)
			}
			for i := 0; i < len(safeBlur); i++ {
				if safeBlur[i] < 0x20 || safeBlur[i] == 0x7f {
					t.Fatalf("sanitizeImageDataURL(%q) retained control byte 0x%02x", blur, safeBlur[i])
				}
			}
		}

		_ = defaultImageURL(src, 320, norm)
		node := Image(src, src, ImageWidths(320), ImageFormats(format), ImageBlurPlaceholder(blur))
		if el, ok := node.(*view.ElementNode); ok && el.Tag == "img" {
			for _, it := range el.Items {
				if a, ok := it.(view.Attr); ok && a.Name == "src" && a.Set {
					low := strings.ToLower(strings.TrimSpace(a.Value))
					if strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "vbscript:") {
						t.Fatalf("Image(%q) emitted unsafe src %q", src, a.Value)
					}
				}
			}
		}
	})
}

func FuzzFontSanitization(f *testing.F) {
	seeds := []struct {
		family string
		src    string
		format string
	}{
		{"Inter", "/fonts/inter.woff2", "woff2"},
		{"Bad; } body {}", "javascript:alert(1)", "ttf"},
		{"Geist", "/fonts/g.OTF?v=1#h", "otf"},
		{"</style><script>", "vbscript:evil()", "woff"},
		{"Font\x00Name", "/fonts/a(1).woff2", "  TTF "},
		{"\u2028\u2029", "data:text/html,hi", ""},
	}
	for _, s := range seeds {
		f.Add(s.family, s.src, s.format)
	}

	f.Fuzz(func(t *testing.T, family, src, format string) {
		tok := cleanCSSFontToken(family)
		if tok2 := cleanCSSFontToken(tok); tok2 != tok {
			t.Fatalf("cleanCSSFontToken not idempotent: %q -> %q -> %q", family, tok, tok2)
		}

		csrc := cleanFontSrc(src)
		if csrc2 := cleanFontSrc(csrc); csrc2 != csrc {
			t.Fatalf("cleanFontSrc not idempotent: %q -> %q -> %q", src, csrc, csrc2)
		}

		_ = detectFontFormat(csrc)
		_ = fontFormatMIME(format)

		spec := DefineFont(family, src, FontDisplay(format), FontWeight(family), FontFallback(family))
		css := spec.CSSRule()
		if css != "" {
			low := strings.ToLower(css)
			if strings.Contains(low, "</style") {
				t.Fatalf("CSSRule() leaked </style for family=%q src=%q: %q", family, src, css)
			}
			for i := 0; i < len(css); i++ {
				if (css[i] < 0x20 && css[i] != '\n') || css[i] == 0x7f {
					t.Fatalf("CSSRule() leaked control byte 0x%02x for family=%q src=%q", css[i], family, src)
				}
			}
		}

		if el, ok := spec.PreloadLink().(*view.ElementNode); ok && el.Tag == "link" {
			for _, it := range el.Items {
				if a, ok := it.(view.Attr); ok && a.Name == "href" && a.Set {
					low := strings.ToLower(strings.TrimSpace(a.Value))
					if strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "vbscript:") {
						t.Fatalf("PreloadLink() emitted unsafe href %q", a.Value)
					}
				}
			}
		}
	})
}
