package h

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// FontOption configures a FontSpec returned by DefineFont.
type FontOption func(*FontSpec)

// FontSpec describes a self-hosted or remote web font along with CLS-safe
// fallback and metric-override metadata.
type FontSpec struct {
	Family       string
	Src          string
	Format       string
	Weight       string
	Style        string
	Display      string
	Fallbacks    []string
	SizeAdjust   string
	UnicodeRange string
}

// FontWeight sets the font-weight descriptor (for example, "400" or "100 900").
func FontWeight(w string) FontOption {
	return func(s *FontSpec) {
		s.Weight = cleanCSSFontToken(w)
	}
}

// FontStyle sets the font-style descriptor (for example, "normal" or "italic").
func FontStyle(st string) FontOption {
	return func(s *FontSpec) {
		s.Style = cleanCSSFontToken(st)
	}
}

// FontDisplay sets the font-display descriptor (default "swap").
func FontDisplay(d string) FontOption {
	return func(s *FontSpec) {
		if clean := cleanCSSFontToken(d); clean != "" {
			s.Display = clean
		}
	}
}

// FontFallback sets the ordered CSS fallback font families used by Stack.
func FontFallback(fallbacks ...string) FontOption {
	return func(s *FontSpec) {
		var out []string
		for _, fb := range fallbacks {
			if clean := cleanCSSFontToken(fb); clean != "" {
				out = append(out, clean)
			}
		}
		s.Fallbacks = out
	}
}

// FontUnicodeRange sets the unicode-range descriptor for subsetted fonts.
func FontUnicodeRange(r string) FontOption {
	return func(s *FontSpec) {
		s.UnicodeRange = cleanCSSFontToken(r)
	}
}

// FontSizeAdjust sets the size-adjust percentage descriptor (for example,
// "105%") to align fallback metrics and minimize CLS during font swap.
func FontSizeAdjust(pct string) FontOption {
	return func(s *FontSpec) {
		s.SizeAdjust = cleanCSSFontToken(pct)
	}
}

// DefineFont constructs a sanitized FontSpec. src is validated via sanitize.URL
// and CSS-injection characters ({};"'\\<> and control chars) are rejected in
// family, display, weight, style, fallbacks, unicode-range, and size-adjust.
// Display defaults to "swap".
func DefineFont(family, src string, opts ...FontOption) FontSpec {
	safeSrc := cleanFontSrc(src)
	spec := FontSpec{
		Family:  cleanCSSFontToken(family),
		Src:     safeSrc,
		Format:  detectFontFormat(safeSrc),
		Display: "swap",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&spec)
		}
	}
	if spec.Display == "" {
		spec.Display = "swap"
	}
	return spec
}

// CSSRule returns a safe @font-face CSS block suitable for external stylesheets
// (no inline <style> tag is emitted). Returns "" if Family or Src is empty or
// fails sanitization.
func (f FontSpec) CSSRule() string {
	family := cleanCSSFontToken(f.Family)
	src := cleanFontSrc(f.Src)
	if family == "" || src == "" {
		return ""
	}
	display := cleanCSSFontToken(f.Display)
	if display == "" {
		display = "swap"
	}
	format := cleanCSSFontToken(f.Format)
	if format == "" {
		format = detectFontFormat(src)
	}

	var b strings.Builder
	b.Grow(160)
	b.WriteString("@font-face {\n")
	b.WriteString("  font-family: '")
	b.WriteString(family)
	b.WriteString("';\n")
	b.WriteString("  src: url('")
	b.WriteString(src)
	b.WriteString("')")
	if format != "" {
		b.WriteString(" format('")
		b.WriteString(format)
		b.WriteString("')")
	}
	b.WriteString(";\n")
	b.WriteString("  font-display: ")
	b.WriteString(display)
	b.WriteString(";\n")
	if w := cleanCSSFontToken(f.Weight); w != "" {
		b.WriteString("  font-weight: ")
		b.WriteString(w)
		b.WriteString(";\n")
	}
	if st := cleanCSSFontToken(f.Style); st != "" {
		b.WriteString("  font-style: ")
		b.WriteString(st)
		b.WriteString(";\n")
	}
	if sa := cleanCSSFontToken(f.SizeAdjust); sa != "" {
		b.WriteString("  size-adjust: ")
		b.WriteString(sa)
		b.WriteString(";\n")
	}
	if ur := cleanCSSFontToken(f.UnicodeRange); ur != "" {
		b.WriteString("  unicode-range: ")
		b.WriteString(ur)
		b.WriteString(";\n")
	}
	b.WriteByte('}')
	return b.String()
}

// Stack returns the CSS font-family stack string, such as
// "'Inter', system-ui, sans-serif". When no Fallbacks are configured, it
// defaults to system-ui, sans-serif.
func (f FontSpec) Stack() string {
	var parts []string
	if family := cleanCSSFontToken(f.Family); family != "" {
		parts = append(parts, "'"+family+"'")
	}
	hasFallback := false
	for _, fb := range f.Fallbacks {
		if clean := cleanCSSFontToken(fb); clean != "" {
			parts = append(parts, clean)
			hasFallback = true
		}
	}
	if !hasFallback {
		parts = append(parts, "system-ui", "sans-serif")
	}
	return strings.Join(parts, ", ")
}

// PreloadLink returns a <link rel="preload" as="font" type="..." href="..." crossorigin="anonymous">
// Node, or None() when Src is empty or unsafe.
func (f FontSpec) PreloadLink() Node {
	src := cleanFontSrc(f.Src)
	if src == "" {
		return None()
	}
	format := cleanCSSFontToken(f.Format)
	if format == "" {
		format = detectFontFormat(src)
	}
	return LinkEl(
		Rel("preload"),
		As("font"),
		Type(fontFormatMIME(format)),
		Href(src),
		CrossOrigin("anonymous"),
	)
}

func cleanCSSFontToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			return ""
		}
		switch c {
		case '{', '}', ';', '"', '\'', '\\', '<', '>':
			return ""
		}
	}
	return s
}

func cleanFontSrc(raw string) string {
	safe, ok := sanitize.URL(raw)
	if !ok || safe == "" {
		return ""
	}
	for i := 0; i < len(safe); i++ {
		c := safe[i]
		if c < 0x20 || c == 0x7f {
			return ""
		}
		switch c {
		case '{', '}', ';', '"', '\'', '\\', '(', ')', '<', '>':
			return ""
		}
	}
	return safe
}

func detectFontFormat(src string) string {
	if src == "" {
		return ""
	}
	path := src
	if idx := strings.IndexAny(path, "?#"); idx >= 0 {
		path = path[:idx]
	}
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".woff2"):
		return "woff2"
	case strings.HasSuffix(lower, ".woff"):
		return "woff"
	case strings.HasSuffix(lower, ".ttf"):
		return "truetype"
	case strings.HasSuffix(lower, ".otf"):
		return "opentype"
	default:
		return "woff2"
	}
}

func fontFormatMIME(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "woff2":
		return "font/woff2"
	case "woff":
		return "font/woff"
	case "truetype", "ttf":
		return "font/ttf"
	case "opentype", "otf":
		return "font/otf"
	default:
		return "font/woff2"
	}
}
