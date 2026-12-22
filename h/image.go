package h

import (
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

type imageConfig struct {
	width       int
	height      int
	sizes       string
	widths      []int
	formats     []string
	loading     string
	decoding    string
	fetchPrio   string
	blurDataURL string
	formatter   func(src string, width int, format string) string
	items       []Item
	manifest    *ImageManifest
	// renderManifest is set only by ImageFallback. Keeping the picture path
	// behind this function value lets the linker drop it from apps that never
	// pass a manifest.
	renderManifest func(cfg *imageConfig, src, alt string) (Node, bool)
}

// ImageOption configures an optimized image element produced by Image.
type ImageOption func(*imageConfig)

// ImageSize sets explicit width and height attributes to reserve layout space
// and prevent Cumulative Layout Shift (CLS). Non-positive values are ignored.
func ImageSize(width, height int) ImageOption {
	return func(cfg *imageConfig) {
		if width > 0 {
			cfg.width = width
		}
		if height > 0 {
			cfg.height = height
		}
	}
}

// ImageSizes sets the HTML sizes attribute used with responsive srcset values.
func ImageSizes(sizes string) ImageOption {
	return func(cfg *imageConfig) {
		cfg.sizes = strings.TrimSpace(sizes)
	}
}

// ImageWidths generates responsive srcset candidates for the given pixel widths
// using ImageURLFormatter or the default "-<w>w" filename suffix.
// Non-positive and duplicate widths are ignored.
func ImageWidths(widths ...int) ImageOption {
	return func(cfg *imageConfig) {
		for _, w := range widths {
			if w <= 0 {
				continue
			}
			dup := false
			for _, existing := range cfg.widths {
				if existing == w {
					dup = true
					break
				}
			}
			if !dup {
				cfg.widths = append(cfg.widths, w)
			}
		}
	}
}

// ImageFormats wraps the rendered <img> inside a <picture> element with
// <source type="image/<fmt>" srcset="..."> elements for each valid format
// (for example, "avif", "webp").
func ImageFormats(formats ...string) ImageOption {
	return func(cfg *imageConfig) {
		for _, raw := range formats {
			f := normalizeImageFormat(raw)
			if f == "" {
				continue
			}
			dup := false
			for _, existing := range cfg.formats {
				if existing == f {
					dup = true
					break
				}
			}
			if !dup {
				cfg.formats = append(cfg.formats, f)
			}
		}
	}
}

// ImagePriority marks the image as above-the-fold LCP priority by setting
// loading="eager", decoding="sync", and fetchpriority="high". It is a shortcut
// for ImageEager, ImageDecoding("sync") and ImageFetchPriority("high") applied
// together, so options given after it override the individual values.
func ImagePriority() ImageOption {
	return func(cfg *imageConfig) {
		cfg.loading = "eager"
		cfg.decoding = "sync"
		cfg.fetchPrio = "high"
	}
}

// ImageEager sets loading="eager" so the browser fetches the image without
// waiting for it to scroll into view. Its fetch priority and decoding are left
// alone; pair it with ImageFetchPriority or ImageDecoding as needed.
func ImageEager() ImageOption {
	return func(cfg *imageConfig) {
		cfg.loading = "eager"
	}
}

// ImageFetchPriority sets the fetchpriority attribute to "high", "low" or
// "auto". Other values are ignored, so the attribute is never emitted with an
// unknown token.
func ImageFetchPriority(priority string) ImageOption {
	return func(cfg *imageConfig) {
		switch p := strings.ToLower(strings.TrimSpace(priority)); p {
		case "high", "low", "auto":
			cfg.fetchPrio = p
		}
	}
}

// ImageDecoding sets the decoding attribute to "sync", "async" or "auto".
// Other values are ignored. "async" keeps image decoding off the main thread,
// which suits an LCP image whose layout is already reserved.
func ImageDecoding(decoding string) ImageOption {
	return func(cfg *imageConfig) {
		switch d := strings.ToLower(strings.TrimSpace(decoding)); d {
		case "sync", "async", "auto":
			cfg.decoding = d
		}
	}
}

// ImageAboveFold sets the loading and fetch options for item i of a grid of
// same-size images, such as a row of thumbnails. Item 0 is the LCP candidate:
// fetchpriority="high", loading="eager", decoding="async". Items 1 to 3 are
// loading="eager" and decoding="async" with no fetchpriority. Every other
// index, including negative ones, is loading="lazy" and decoding="async".
// Unlike ImagePriority it never sets decoding="sync".
func ImageAboveFold(i int) ImageOption {
	return func(cfg *imageConfig) {
		switch {
		case i == 0:
			cfg.loading, cfg.decoding, cfg.fetchPrio = "eager", "async", "high"
		case i > 0 && i <= 3:
			cfg.loading, cfg.decoding, cfg.fetchPrio = "eager", "async", ""
		default:
			cfg.loading, cfg.decoding, cfg.fetchPrio = "lazy", "async", ""
		}
	}
}

// ImageBlurPlaceholder attaches a validated data:image/ placeholder URI to the
// data-fw-blur attribute. The framework reads that attribute nowhere: it applies
// no blur, no progressive decode and no inline style. Application CSS or script
// must read data-fw-blur and draw the placeholder itself. Without that code the
// option only adds the attribute and its bytes to the markup.
// Non-image, javascript:, malformed, or control-character-bearing URIs are ignored.
func ImageBlurPlaceholder(dataURL string) ImageOption {
	return func(cfg *imageConfig) {
		if safe, ok := sanitizeImageDataURL(dataURL); ok {
			cfg.blurDataURL = safe
		}
	}
}

// ImageURLFormatter overrides how responsive and format-negotiated candidate
// URLs are built for srcset generation. When width is 0, no width suffix is
// requested. When format is empty, the original image format should be preserved.
func ImageURLFormatter(fn func(src string, width int, format string) string) ImageOption {
	return func(cfg *imageConfig) {
		cfg.formatter = fn
	}
}

// ImageItems forwards additional h.Item values (such as css.Class, h.ID, or
// h.TestID) onto the rendered <img> element.
func ImageItems(items ...Item) ImageOption {
	return func(cfg *imageConfig) {
		if len(items) > 0 {
			cfg.items = append(cfg.items, items...)
		}
	}
}

// Image builds an optimized, CLS-safe, Strict-CSP <img> node (or <picture> when
// ImageFormats is configured). src is sanitized via sanitize.URL, loading
// defaults to "lazy", decoding defaults to "async", and alt is always emitted
// (including alt="" for decorative images to satisfy FW-VET-A11Y-IMG-ALT).
// Candidate URLs in srcset (and <source> srcset) have ',' and ASCII whitespace
// percent-encoded so a URL containing them keeps its meaning; src is not
// encoded. Callers that build their own URLs with ImageURLFormatter need not
// pre-encode them.
func Image(src, alt string, opts ...ImageOption) Node {
	var cfg imageConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	if cfg.renderManifest != nil {
		if node, ok := cfg.renderManifest(&cfg, src, alt); ok {
			return node
		}
	}

	safeSrc, srcOK := sanitize.URL(src)
	formatter := cfg.formatter
	if formatter == nil {
		formatter = defaultImageURL
	}

	imgItems := make([]Item, 0, 10+len(cfg.items))
	imgItems = append(imgItems, strAttr("src", safeSrc))
	imgItems = append(imgItems, Alt(alt))

	if cfg.width > 0 {
		imgItems = append(imgItems, Width(strconv.Itoa(cfg.width)))
	}
	if cfg.height > 0 {
		imgItems = append(imgItems, Height(strconv.Itoa(cfg.height)))
	}

	loading, decoding := cfg.loading, cfg.decoding
	if loading == "" {
		loading = "lazy"
	}
	if decoding == "" {
		decoding = "async"
	}
	imgItems = append(imgItems, strAttr("loading", loading), strAttr("decoding", decoding))
	if cfg.fetchPrio != "" {
		imgItems = append(imgItems, strAttr("fetchpriority", cfg.fetchPrio))
	}

	if srcOK && safeSrc != "" {
		if len(cfg.widths) > 0 {
			if safeSrcset := sanitize.Srcset(buildImageSrcset(safeSrc, cfg.widths, "", formatter)); safeSrcset != "" {
				imgItems = append(imgItems, strAttr("srcset", safeSrcset))
			}
		}
		if cfg.sizes != "" {
			imgItems = append(imgItems, strAttr("sizes", cfg.sizes))
		}
	}

	if cfg.blurDataURL != "" {
		imgItems = append(imgItems, strAttr("data-fw-blur", cfg.blurDataURL))
	}

	if len(cfg.items) > 0 {
		imgItems = append(imgItems, cfg.items...)
	}

	imgNode := elem("img", imgItems...)

	if len(cfg.formats) == 0 || !srcOK || safeSrc == "" {
		return imgNode
	}

	picItems := make([]Item, 0, len(cfg.formats)+1)
	for _, format := range cfg.formats {
		mime := imageFormatMIME(format)
		if mime == "" {
			continue
		}
		var rawSrcset string
		if len(cfg.widths) > 0 {
			rawSrcset = buildImageSrcset(safeSrc, cfg.widths, format, formatter)
		} else {
			rawSrcset = escapeSrcsetURL(formatter(safeSrc, 0, format))
		}
		safeSrcset := sanitize.Srcset(rawSrcset)
		if safeSrcset == "" {
			continue
		}
		sourceItems := make([]Item, 0, 3)
		sourceItems = append(sourceItems,
			Type(mime),
			strAttr("srcset", safeSrcset),
		)
		if cfg.sizes != "" {
			sourceItems = append(sourceItems, strAttr("sizes", cfg.sizes))
		}
		picItems = append(picItems, elem("source", sourceItems...))
	}

	if len(picItems) == 0 {
		return imgNode
	}
	picItems = append(picItems, imgNode)
	return elem("picture", picItems...)
}

// escapeSrcsetURL percent-encodes the bytes that split a srcset candidate: ','
// separates candidates and ASCII whitespace separates the URL from its
// descriptor, so a candidate URL must encode them to name the same file. The
// common case has none of them and returns s unchanged without allocating. No
// package-level state is used, so unused client builds pay nothing for it.
func escapeSrcsetURL(s string) string {
	if !needsSrcsetEscape(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ',':
			b.WriteString("%2C")
		case ' ':
			b.WriteString("%20")
		case '\t':
			b.WriteString("%09")
		case '\n':
			b.WriteString("%0A")
		case '\f':
			b.WriteString("%0C")
		case '\r':
			b.WriteString("%0D")
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func needsSrcsetEscape(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ',', ' ', '\t', '\n', '\f', '\r':
			return true
		}
	}
	return false
}

func buildImageSrcset(src string, widths []int, format string, formatter func(string, int, string) string) string {
	var b strings.Builder
	for _, w := range widths {
		candidate := formatter(src, w, format)
		if candidate == "" {
			continue
		}
		candidate = escapeSrcsetURL(candidate)
		if b.Len() > 0 {
			b.WriteString(", ")
		}
		b.WriteString(candidate)
		b.WriteByte(' ')
		b.WriteString(strconv.Itoa(w))
		b.WriteByte('w')
	}
	return b.String()
}

func defaultImageURL(src string, width int, format string) string {
	suffixIdx := strings.IndexAny(src, "?#")
	pathPart := src
	suffixPart := ""
	if suffixIdx >= 0 {
		pathPart = src[:suffixIdx]
		suffixPart = src[suffixIdx:]
	}

	slash := strings.LastIndexByte(pathPart, '/')
	dot := strings.LastIndexByte(pathPart, '.')
	base := pathPart
	ext := ""
	if dot > slash {
		base = pathPart[:dot]
		ext = pathPart[dot:]
	}

	if format != "" {
		ext = "." + format
	}

	var b strings.Builder
	b.Grow(len(src) + 16)
	b.WriteString(base)
	if width > 0 {
		b.WriteByte('-')
		b.WriteString(strconv.Itoa(width))
		b.WriteByte('w')
	}
	b.WriteString(ext)
	b.WriteString(suffixPart)
	return b.String()
}

func normalizeImageFormat(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, ".")
	if s == "" {
		return ""
	}
	// RFC 6838 §4.2: media subtype names must start with an ASCII letter or digit.
	// Requiring an alphanumeric first byte guarantees idempotency and rejects
	// malformed dot/punctuation prefixes (such as "..", "..avif", "+xml") that
	// would otherwise emit invalid MIME types like "image/.".
	if c0 := s[0]; !((c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9')) {
		return ""
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
		if !ok {
			return ""
		}
	}
	return s
}

func imageFormatMIME(format string) string {
	switch format {
	case "avif":
		return "image/avif"
	case "webp":
		return "image/webp"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "svg":
		return "image/svg+xml"
	case "jxl":
		return "image/jxl"
	case "heic":
		return "image/heic"
	case "heif":
		return "image/heif"
	case "":
		return ""
	default:
		return "image/" + format
	}
}

func sanitizeImageDataURL(raw string) (string, bool) {
	// Trim leading/trailing ASCII control characters and spaces.
	start := 0
	for start < len(raw) && (raw[start] <= 0x20 || raw[start] == 0x7f) {
		start++
	}
	end := len(raw)
	for end > start && (raw[end-1] <= 0x20 || raw[end-1] == 0x7f) {
		end--
	}
	s := raw[start:end]
	const prefix = "data:image/"
	if len(s) <= len(prefix) {
		return "", false
	}
	// Reject any embedded ASCII control characters.
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return "", false
		}
	}
	// Case-insensitive prefix check for "data:image/".
	for i := 0; i < len(prefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return "", false
		}
	}
	rest := s[len(prefix):]
	comma := strings.IndexByte(rest, ',')
	if comma <= 0 {
		return "", false
	}
	header := rest[:comma]
	subtype := header
	if semi := strings.IndexByte(header, ';'); semi >= 0 {
		subtype = header[:semi]
	}
	if subtype == "" {
		return "", false
	}
	// RFC 6838 §4.2: media subtype names must start with an ASCII letter or digit,
	// rejecting malformed placeholders such as "data:image/.,..." or "data:image/..,..."
	if c0 := subtype[0]; !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || (c0 >= '0' && c0 <= '9')) {
		return "", false
	}
	for i := 1; i < len(subtype); i++ {
		c := subtype[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '+' || c == '-' || c == '_'
		if !ok {
			return "", false
		}
	}
	return s, true
}
