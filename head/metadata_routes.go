//go:build !js || !wasm

package head

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// SitemapEntry represents a single <url> entry in an XML sitemap.
type SitemapEntry struct {
	URL        string
	LastMod    string
	ChangeFreq string
	Priority   float64
}

type sitemapURLSet struct {
	XMLName xml.Name     `xml:"urlset"`
	XMLNS   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}

type sitemapURL struct {
	Loc        string `xml:"loc"`
	LastMod    string `xml:"lastmod,omitempty"`
	ChangeFreq string `xml:"changefreq,omitempty"`
	Priority   string `xml:"priority,omitempty"`
}

// SitemapHandler returns an http.Handler serving a UTF-8 XML sitemap.
// Unsafe non-http(s) URLs are rejected and omitted. All fields are strictly
// XML-escaped via encoding/xml.
func SitemapHandler(entries func(*http.Request) []SitemapEntry) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		doc := sitemapURLSet{
			XMLNS: "http://www.sitemaps.org/schemas/sitemap/0.9",
		}
		if entries != nil {
			for _, e := range entries(r) {
				loc, ok := sanitizeAbsoluteHTTPURL(e.URL)
				if !ok {
					continue
				}
				u := sitemapURL{
					Loc:        loc,
					LastMod:    stripASCIIControlChars(e.LastMod),
					ChangeFreq: stripASCIIControlChars(e.ChangeFreq),
				}
				if e.Priority > 0 && e.Priority <= 1.0 {
					u.Priority = strconv.FormatFloat(e.Priority, 'f', 1, 64)
				}
				doc.URLs = append(doc.URLs, u)
			}
		}

		var buf bytes.Buffer
		buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
		enc := xml.NewEncoder(&buf)
		if err := enc.Encode(doc); err != nil {
			http.Error(w, "failed to encode sitemap", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
	})
}

// RobotsRule represents a User-agent block in robots.txt.
type RobotsRule struct {
	UserAgent  string
	Allow      []string
	Disallow   []string
	CrawlDelay int
}

// RobotsTxtHandler returns an http.Handler serving a sanitized robots.txt file.
// CR, LF, and ASCII control characters are stripped from all fields to prevent
// directive injection. If sitemapURL is a valid http(s) URL after sanitization,
// a Sitemap directive is appended.
func RobotsTxtHandler(rules []RobotsRule, sitemapURL string) http.Handler {
	var b strings.Builder
	for _, rule := range rules {
		ua := stripASCIIControlChars(strings.TrimSpace(rule.UserAgent))
		if ua == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("User-agent: ")
		b.WriteString(ua)
		b.WriteByte('\n')
		for _, a := range rule.Allow {
			if clean := stripASCIIControlChars(strings.TrimSpace(a)); clean != "" {
				b.WriteString("Allow: ")
				b.WriteString(clean)
				b.WriteByte('\n')
			}
		}
		for _, d := range rule.Disallow {
			if clean := stripASCIIControlChars(strings.TrimSpace(d)); clean != "" {
				b.WriteString("Disallow: ")
				b.WriteString(clean)
				b.WriteByte('\n')
			}
		}
		if rule.CrawlDelay > 0 {
			b.WriteString("Crawl-delay: ")
			b.WriteString(strconv.Itoa(rule.CrawlDelay))
			b.WriteByte('\n')
		}
	}

	if safeSitemap, ok := sanitizeAbsoluteHTTPURL(stripASCIIControlChars(sitemapURL)); ok {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("Sitemap: ")
		b.WriteString(safeSitemap)
		b.WriteByte('\n')
	}

	payload := []byte(b.String())
	contentLen := strconv.Itoa(len(payload))
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Length", contentLen)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	})
}

// OGImageSpec configures a generated Open Graph social preview card PNG.
type OGImageSpec struct {
	Title       string
	Subtitle    string
	Badge       string
	Width       int
	Height      int
	BgStart     color.RGBA
	BgEnd       color.RGBA
	TextColor   color.RGBA
	AccentColor color.RGBA
}

const (
	defaultOGWidth  = 1200
	defaultOGHeight = 630
	maxOGDimension  = 4096
)

// RenderOGImagePNG renders a gradient social card with an accent bar and
// crisp built-in 5x7 scalable bitmap ASCII text into PNG bytes using only
// the Go standard library.
func RenderOGImagePNG(spec OGImageSpec) ([]byte, error) {
	w := spec.Width
	h := spec.Height
	if w <= 0 {
		w = defaultOGWidth
	}
	if h <= 0 {
		h = defaultOGHeight
	}
	if w > maxOGDimension {
		w = maxOGDimension
	}
	if h > maxOGDimension {
		h = maxOGDimension
	}

	bgStart := spec.BgStart
	if bgStart.A == 0 {
		bgStart = color.RGBA{R: 15, G: 23, B: 42, A: 255}
	}
	bgEnd := spec.BgEnd
	if bgEnd.A == 0 {
		bgEnd = color.RGBA{R: 30, G: 58, B: 138, A: 255}
	}
	textCol := spec.TextColor
	if textCol.A == 0 {
		textCol = color.RGBA{R: 248, G: 250, B: 252, A: 255}
	}
	accent := spec.AccentColor
	if accent.A == 0 {
		accent = color.RGBA{R: 56, G: 189, B: 248, A: 255}
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	drawDiagonalGradient(img, bgStart, bgEnd)

	// Decorative accent bar on the left edge and subtle top accent line.
	barW := w / 60
	if barW < 8 {
		barW = 8
	}
	fillRect(img, 0, 0, barW, h, accent)
	topH := h / 120
	if topH < 3 {
		topH = 3
	}
	fillRect(img, 0, 0, w, topH, accent)

	// Subtle decorative corner glow.
	subCol := blendRGBA(textCol, bgStart, 0.22)

	padX := w / 15
	if padX < barW+12 {
		padX = barW + 12
	}
	padY := h / 8
	if padY < 24 {
		padY = 24
	}
	contentW := w - padX*2
	if contentW < 40 {
		contentW = w - padX
	}

	y := padY

	// Badge pill.
	if badge := cleanASCIIText(spec.Badge); badge != "" {
		badgeScale := maxInt(2, h/210)
		textW := bitmapTextWidth(badge, badgeScale)
		pillPadX := badgeScale * 6
		pillPadY := badgeScale * 3
		pillW := textW + pillPadX*2
		pillH := 7*badgeScale + pillPadY*2
		pillBg := blendRGBA(accent, bgStart, 0.72)
		fillRect(img, padX, y, padX+pillW, y+pillH, pillBg)
		badgeTextCol := pickContrastColor(accent)
		drawBitmapText(img, padX+pillPadX, y+pillPadY, badge, badgeScale, badgeTextCol)
		y += pillH + badgeScale*10
	}

	// Title text (word-wrapped).
	if title := cleanASCIIText(spec.Title); title != "" {
		titleScale := maxInt(2, h/72)
		maxCols := maxInt(1, (contentW+titleScale)/(6*titleScale))
		lines := wrapBitmapLines(title, maxCols, 3)
		lineHeight := 10 * titleScale
		for _, line := range lines {
			if y+7*titleScale > h-padY/2 {
				break
			}
			drawBitmapText(img, padX, y, line, titleScale, textCol)
			y += lineHeight
		}
		y += titleScale * 3
	}

	// Subtitle text (word-wrapped).
	if subtitle := cleanASCIIText(spec.Subtitle); subtitle != "" {
		subScale := maxInt(1, h/160)
		maxCols := maxInt(1, (contentW+subScale)/(6*subScale))
		lines := wrapBitmapLines(subtitle, maxCols, 3)
		lineHeight := 10 * subScale
		for _, line := range lines {
			if y+7*subScale > h-padY/3 {
				break
			}
			drawBitmapText(img, padX, y, line, subScale, subCol)
			y += lineHeight
		}
	}

	// Bottom accent divider.
	dividerY := h - padY/2
	if dividerY > y+8 && dividerY < h-4 {
		fillRect(img, padX, dividerY, padX+minInt(contentW, 180), dividerY+4, accent)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// OGImageHandler returns an http.Handler serving a dynamically generated PNG
// Open Graph card with Cache-Control: public, max-age=3600 and a strong ETag.
func OGImageHandler(build func(*http.Request) OGImageSpec) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var spec OGImageSpec
		if build != nil {
			spec = build(r)
		}
		data, err := RenderOGImagePNG(spec)
		if err != nil {
			http.Error(w, "failed to render og image", http.StatusInternalServerError)
			return
		}
		sum := sha256.Sum256(data)
		etag := `"` + hex.EncodeToString(sum[:16]) + `"`

		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("ETag", etag)

		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}

		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})
}

func sanitizeAbsoluteHTTPURL(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return "", false
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	return s, true
}

func stripASCIIControlChars(s string) string {
	hasCtrl := false
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			hasCtrl = true
			break
		}
	}
	if !hasCtrl {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x20 && s[i] != 0x7f {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func drawDiagonalGradient(img *image.RGBA, c0, c1 color.RGBA) {
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	denom := float64((w - 1) + (h - 1))
	if denom <= 0 {
		denom = 1
	}
	dr := float64(int(c1.R) - int(c0.R))
	dg := float64(int(c1.G) - int(c0.G))
	db := float64(int(c1.B) - int(c0.B))
	for y := 0; y < h; y++ {
		rowOffset := y * img.Stride
		for x := 0; x < w; x++ {
			t := float64(x+y) / denom
			off := rowOffset + x*4
			img.Pix[off] = uint8(float64(c0.R) + dr*t)
			img.Pix[off+1] = uint8(float64(c0.G) + dg*t)
			img.Pix[off+2] = uint8(float64(c0.B) + db*t)
			img.Pix[off+3] = 255
		}
	}
}

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	for y := y0; y < y1; y++ {
		row := (y - b.Min.Y) * img.Stride
		for x := x0; x < x1; x++ {
			off := row + (x-b.Min.X)*4
			img.Pix[off] = c.R
			img.Pix[off+1] = c.G
			img.Pix[off+2] = c.B
			img.Pix[off+3] = 255
		}
	}
}

func blendRGBA(fg, bg color.RGBA, alpha float64) color.RGBA {
	inv := 1.0 - alpha
	return color.RGBA{
		R: uint8(float64(fg.R)*alpha + float64(bg.R)*inv),
		G: uint8(float64(fg.G)*alpha + float64(bg.G)*inv),
		B: uint8(float64(fg.B)*alpha + float64(bg.B)*inv),
		A: 255,
	}
}

func pickContrastColor(bg color.RGBA) color.RGBA {
	lum := 0.299*float64(bg.R) + 0.587*float64(bg.G) + 0.114*float64(bg.B)
	if lum > 140 {
		return color.RGBA{R: 15, G: 23, B: 42, A: 255}
	}
	return color.RGBA{R: 248, G: 250, B: 252, A: 255}
}

func cleanASCIIText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if r >= 0x20 && r <= 0x7e {
			b.WriteByte(byte(r))
			lastSpace = r == ' '
		} else if r > 0x7e {
			b.WriteByte('?')
			lastSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

func bitmapTextWidth(s string, scale int) int {
	if len(s) == 0 || scale <= 0 {
		return 0
	}
	return (len(s)*6 - 1) * scale
}

func wrapBitmapLines(s string, maxCols, maxLines int) []string {
	if s == "" || maxCols <= 0 || maxLines <= 0 {
		return nil
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	cur := ""
	for _, w := range words {
		if cur == "" {
			for len(w) > maxCols && len(lines) < maxLines-1 {
				lines = append(lines, w[:maxCols])
				w = w[maxCols:]
			}
			if len(w) > maxCols {
				lines = append(lines, w[:maxCols])
				return lines
			}
			cur = w
			continue
		}
		if len(cur)+1+len(w) <= maxCols {
			cur += " " + w
			continue
		}
		lines = append(lines, cur)
		if len(lines) >= maxLines {
			return lines
		}
		cur = w
		for len(cur) > maxCols && len(lines) < maxLines-1 {
			lines = append(lines, cur[:maxCols])
			cur = cur[maxCols:]
		}
		if len(cur) > maxCols {
			cur = cur[:maxCols]
		}
	}
	if cur != "" && len(lines) < maxLines {
		lines = append(lines, cur)
	}
	return lines
}

func drawBitmapText(img *image.RGBA, x, y int, s string, scale int, col color.RGBA) {
	if scale <= 0 {
		scale = 1
	}
	cx := x
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch < 0x20 || ch > 0x7e {
			ch = '?'
		}
		glyph := font5x7[ch-0x20]
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			if bits == 0 {
				continue
			}
			for colIdx := 0; colIdx < 5; colIdx++ {
				if (bits & (1 << (4 - colIdx))) != 0 {
					px := cx + colIdx*scale
					py := y + row*scale
					fillRect(img, px, py, px+scale, py+scale, col)
				}
			}
		}
		cx += 6 * scale
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// font5x7 contains a crisp 5x7 pixel bitmap font for printable ASCII 0x20..0x7E.
// Each row uses the lowest 5 bits (bit 4 = leftmost pixel, bit 0 = rightmost pixel).
var font5x7 = [95][7]uint8{
	{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}, // ' '
	{0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04}, // '!'
	{0x0A, 0x0A, 0x0A, 0x00, 0x00, 0x00, 0x00}, // '"'
	{0x0A, 0x0A, 0x1F, 0x0A, 0x1F, 0x0A, 0x0A}, // '#'
	{0x04, 0x0F, 0x14, 0x0E, 0x05, 0x1E, 0x04}, // '$'
	{0x18, 0x19, 0x02, 0x04, 0x08, 0x13, 0x03}, // '%'
	{0x0C, 0x12, 0x14, 0x08, 0x15, 0x12, 0x0D}, // '&'
	{0x04, 0x04, 0x08, 0x00, 0x00, 0x00, 0x00}, // '\''
	{0x02, 0x04, 0x08, 0x08, 0x08, 0x04, 0x02}, // '('
	{0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08}, // ')'
	{0x00, 0x04, 0x15, 0x0E, 0x15, 0x04, 0x00}, // '*'
	{0x00, 0x04, 0x04, 0x1F, 0x04, 0x04, 0x00}, // '+'
	{0x00, 0x00, 0x00, 0x00, 0x0C, 0x04, 0x08}, // ','
	{0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00}, // '-'
	{0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C}, // '.'
	{0x00, 0x01, 0x02, 0x04, 0x08, 0x10, 0x00}, // '/'
	{0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E}, // '0'
	{0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E}, // '1'
	{0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F}, // '2'
	{0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E}, // '3'
	{0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02}, // '4'
	{0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E}, // '5'
	{0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E}, // '6'
	{0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08}, // '7'
	{0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E}, // '8'
	{0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C}, // '9'
	{0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x0C, 0x00}, // ':'
	{0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x04, 0x08}, // ';'
	{0x02, 0x04, 0x08, 0x10, 0x08, 0x04, 0x02}, // '<'
	{0x00, 0x00, 0x1F, 0x00, 0x1F, 0x00, 0x00}, // '='
	{0x08, 0x04, 0x02, 0x01, 0x02, 0x04, 0x08}, // '>'
	{0x0E, 0x11, 0x01, 0x02, 0x04, 0x00, 0x04}, // '?'
	{0x0E, 0x11, 0x01, 0x0D, 0x15, 0x15, 0x0E}, // '@'
	{0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11}, // 'A'
	{0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E}, // 'B'
	{0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E}, // 'C'
	{0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C}, // 'D'
	{0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F}, // 'E'
	{0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10}, // 'F'
	{0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F}, // 'G'
	{0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11}, // 'H'
	{0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E}, // 'I'
	{0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C}, // 'J'
	{0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11}, // 'K'
	{0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F}, // 'L'
	{0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11}, // 'M'
	{0x11, 0x11, 0x19, 0x15, 0x13, 0x11, 0x11}, // 'N'
	{0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E}, // 'O'
	{0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10}, // 'P'
	{0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D}, // 'Q'
	{0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11}, // 'R'
	{0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E}, // 'S'
	{0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04}, // 'T'
	{0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E}, // 'U'
	{0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04}, // 'V'
	{0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11}, // 'W'
	{0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11}, // 'X'
	{0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04}, // 'Y'
	{0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F}, // 'Z'
	{0x0E, 0x08, 0x08, 0x08, 0x08, 0x08, 0x0E}, // '['
	{0x00, 0x10, 0x08, 0x04, 0x02, 0x01, 0x00}, // '\\'
	{0x0E, 0x02, 0x02, 0x02, 0x02, 0x02, 0x0E}, // ']'
	{0x04, 0x0A, 0x11, 0x00, 0x00, 0x00, 0x00}, // '^'
	{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F}, // '_'
	{0x08, 0x04, 0x02, 0x00, 0x00, 0x00, 0x00}, // '`'
	{0x00, 0x00, 0x0E, 0x01, 0x0F, 0x11, 0x0F}, // 'a'
	{0x10, 0x10, 0x16, 0x19, 0x11, 0x11, 0x1E}, // 'b'
	{0x00, 0x00, 0x0E, 0x10, 0x10, 0x11, 0x0E}, // 'c'
	{0x01, 0x01, 0x0D, 0x13, 0x11, 0x11, 0x0F}, // 'd'
	{0x00, 0x00, 0x0E, 0x11, 0x1F, 0x10, 0x0E}, // 'e'
	{0x06, 0x09, 0x08, 0x1C, 0x08, 0x08, 0x08}, // 'f'
	{0x00, 0x0F, 0x11, 0x11, 0x0F, 0x01, 0x0E}, // 'g'
	{0x10, 0x10, 0x16, 0x19, 0x11, 0x11, 0x11}, // 'h'
	{0x04, 0x00, 0x0C, 0x04, 0x04, 0x04, 0x0E}, // 'i'
	{0x02, 0x00, 0x06, 0x02, 0x02, 0x12, 0x0C}, // 'j'
	{0x10, 0x10, 0x12, 0x14, 0x18, 0x14, 0x12}, // 'k'
	{0x0C, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E}, // 'l'
	{0x00, 0x00, 0x1A, 0x15, 0x15, 0x11, 0x11}, // 'm'
	{0x00, 0x00, 0x16, 0x19, 0x11, 0x11, 0x11}, // 'n'
	{0x00, 0x00, 0x0E, 0x11, 0x11, 0x11, 0x0E}, // 'o'
	{0x00, 0x00, 0x1E, 0x11, 0x1E, 0x10, 0x10}, // 'p'
	{0x00, 0x00, 0x0D, 0x13, 0x0F, 0x01, 0x01}, // 'q'
	{0x00, 0x00, 0x16, 0x19, 0x10, 0x10, 0x10}, // 'r'
	{0x00, 0x00, 0x0E, 0x10, 0x0E, 0x01, 0x1E}, // 's'
	{0x08, 0x08, 0x1C, 0x08, 0x08, 0x09, 0x06}, // 't'
	{0x00, 0x00, 0x11, 0x11, 0x11, 0x13, 0x0D}, // 'u'
	{0x00, 0x00, 0x11, 0x11, 0x11, 0x0A, 0x04}, // 'v'
	{0x00, 0x00, 0x11, 0x11, 0x15, 0x15, 0x0A}, // 'w'
	{0x00, 0x00, 0x11, 0x0A, 0x04, 0x0A, 0x11}, // 'x'
	{0x00, 0x00, 0x11, 0x11, 0x0F, 0x01, 0x0E}, // 'y'
	{0x00, 0x00, 0x1F, 0x02, 0x04, 0x08, 0x1F}, // 'z'
	{0x02, 0x04, 0x04, 0x08, 0x04, 0x04, 0x02}, // '{'
	{0x04, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04}, // '|'
	{0x08, 0x04, 0x04, 0x02, 0x04, 0x04, 0x08}, // '}'
	{0x00, 0x00, 0x08, 0x15, 0x02, 0x00, 0x00}, // '~'
}
