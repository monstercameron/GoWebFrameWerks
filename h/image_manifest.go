package h

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// imageManifestSchemaVersion is the only fw-images.json schema ParseImageManifest reads.
const imageManifestSchemaVersion = 1

// ImageManifest is a parsed fw-images.json, the file `fw build` writes when
// fw.json has an "images" section. It lists, for each source picture, the
// variant files that exist on disk, so markup built from it never points at a
// file that is missing. A nil *ImageManifest is valid and lists nothing.
type ImageManifest struct {
	entries []ImageEntry
	index   map[string]int
}

// ImageEntry describes one source picture: its intrinsic size, whether it has
// transparency, and every generated variant. Variants are sorted by format
// (avif, webp, then the universal jpeg or png) and by ascending width.
type ImageEntry struct {
	// Source is the picture's path relative to app.publicDir, for example "img/hero.jpg".
	Source string
	// Width and Height are the intrinsic pixel size after EXIF orientation.
	Width  int
	Height int
	// Alpha reports whether the source has transparency. It selects png as the universal fallback.
	Alpha bool
	// Variants lists every generated file of the source, including the full-size one.
	Variants []ImageVariant
}

// ImageVariant is one generated file of a source picture.
type ImageVariant struct {
	// Format is "avif", "webp", "jpeg" or "png".
	Format string
	Width  int
	Height int
	// File is the path relative to the site root, for example "images/img/hero-640w.1a2b3c4d5e6f.webp".
	// Serve it at "/" + File.
	File string
	// Bytes is the size of the file the build wrote.
	Bytes int64
}

// ParseImageManifest reads the fw-images.json bytes that `fw build` writes. It
// accepts only schemaVersion 1, rejects absolute or traversing file paths and
// duplicate sources, and ignores unknown keys. It uses a small built-in JSON
// reader so that the manifest costs a Wasm build nothing unless it is parsed.
// Every error carries FW-IMAGE-MANIFEST.
func ParseImageManifest(data []byte) (*ImageManifest, error) {
	doc, err := parseJSONDocument(data)
	if err != nil {
		return nil, errcode.New(errcode.ImageManifest, "image manifest is not valid JSON", err)
	}
	return decodeImageManifest(doc)
}

func decodeImageManifest(doc any) (*ImageManifest, error) {
	root, ok := doc.(jsonObject)
	if !ok {
		return nil, errManifest("manifest must be a JSON object")
	}
	version, ok := root.intField("schemaVersion")
	if !ok || version != imageManifestSchemaVersion {
		return nil, errManifest("unsupported image manifest schemaVersion")
	}
	rawEntries, ok := root.get("entries").([]any)
	if !ok {
		return nil, errManifest("image manifest needs an entries array")
	}
	m := &ImageManifest{
		entries: make([]ImageEntry, 0, len(rawEntries)),
		index:   make(map[string]int, len(rawEntries)),
	}
	for _, raw := range rawEntries {
		obj, ok := raw.(jsonObject)
		if !ok {
			return nil, errManifest("image manifest entry must be an object")
		}
		e, err := decodeImageEntry(obj)
		if err != nil {
			return nil, err
		}
		if _, dup := m.index[e.Source]; dup {
			return nil, errManifest("image manifest lists source " + quoteField(e.Source) + " twice")
		}
		m.index[e.Source] = len(m.entries)
		m.entries = append(m.entries, e)
	}
	return m, nil
}

func decodeImageEntry(obj jsonObject) (ImageEntry, error) {
	var e ImageEntry
	src, ok := obj.stringField("source")
	if !ok || !validManifestPath(src) {
		return e, errManifest("image manifest entry has a missing or unsafe source")
	}
	e.Source = src
	w, okW := obj.intField("width")
	h, okH := obj.intField("height")
	if !okW || !okH || w <= 0 || h <= 0 {
		return e, errManifest("image manifest entry " + quoteField(src) + " needs a positive width and height")
	}
	e.Width, e.Height = int(w), int(h)
	e.Alpha = obj.boolField("alpha")
	rawVariants, ok := obj.get("variants").([]any)
	if !ok {
		return e, errManifest("image manifest entry " + quoteField(src) + " needs a variants array")
	}
	e.Variants = make([]ImageVariant, 0, len(rawVariants))
	for _, raw := range rawVariants {
		vo, ok := raw.(jsonObject)
		if !ok {
			return e, errManifest("image manifest variant must be an object")
		}
		v, err := decodeImageVariant(vo)
		if err != nil {
			return e, err
		}
		e.Variants = append(e.Variants, v)
	}
	return e, nil
}

func decodeImageVariant(obj jsonObject) (ImageVariant, error) {
	var v ImageVariant
	format, _ := obj.stringField("format")
	switch format {
	case "avif", "webp", "jpeg", "png":
		v.Format = format
	default:
		return v, errManifest("image manifest variant has unknown format " + quoteField(format))
	}
	file, ok := obj.stringField("file")
	if !ok || !validManifestPath(file) {
		return v, errManifest("image manifest variant has a missing or unsafe file")
	}
	v.File = file
	w, okW := obj.intField("width")
	h, okH := obj.intField("height")
	if !okW || !okH || w <= 0 || h <= 0 {
		return v, errManifest("image manifest variant " + quoteField(file) + " needs a positive width and height")
	}
	v.Width, v.Height = int(w), int(h)
	if b, ok := obj.intField("bytes"); ok && b >= 0 {
		v.Bytes = b
	}
	return v, nil
}

// validManifestPath accepts a relative slash path with no empty, "." or ".."
// segment, no backslash and no control byte. Manifest paths become URLs and are
// never allowed to name a file outside the site root.
func validManifestPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsRune(p, '\\') {
		return false
	}
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 || p[i] == 0x7f {
			return false
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func errManifest(msg string) error {
	return errcode.New(errcode.ImageManifest, msg, nil)
}

// Lookup returns the entry for src. src is matched after dropping any query or
// fragment and a leading "/", so "/img/hero.jpg" and "img/hero.jpg" name the
// same source. A nil manifest finds nothing.
func (m *ImageManifest) Lookup(src string) (ImageEntry, bool) {
	if m == nil {
		return ImageEntry{}, false
	}
	key := src
	if i := strings.IndexAny(key, "?#"); i >= 0 {
		key = key[:i]
	}
	key = strings.TrimPrefix(key, "/")
	i, ok := m.index[key]
	if !ok {
		return ImageEntry{}, false
	}
	return m.entries[i], true
}

// Entries returns every source in the manifest, in the order the build wrote
// them (sorted by source path). The slice is a copy.
func (m *ImageManifest) Entries() []ImageEntry {
	if m == nil {
		return nil
	}
	out := make([]ImageEntry, len(m.entries))
	copy(out, m.entries)
	return out
}

// Negotiate chooses the variant to serve for one picture from an HTTP Accept
// header and the display width in CSS pixels. It prefers avif, then webp when
// the client lists that type, and otherwise the universal jpeg or png. Within
// a format it takes the smallest width that is at least width, or the largest
// when none is. Responses that depend on Accept must send "Vary: Accept".
func (e ImageEntry) Negotiate(accept string, width int) (ImageVariant, bool) {
	order := make([]string, 0, 3)
	if acceptsImageType(accept, "image/avif") {
		order = append(order, "avif")
	}
	if acceptsImageType(accept, "image/webp") {
		order = append(order, "webp")
	}
	if e.Alpha {
		order = append(order, "png", "jpeg")
	} else {
		order = append(order, "jpeg", "png")
	}
	for _, format := range order {
		if v, ok := e.variantForWidth(format, width); ok {
			return v, true
		}
	}
	return ImageVariant{}, false
}

func (e ImageEntry) variantForWidth(format string, width int) (ImageVariant, bool) {
	var best, largest ImageVariant
	found, foundLargest := false, false
	for _, v := range e.Variants {
		if v.Format != format {
			continue
		}
		if !foundLargest || v.Width > largest.Width {
			largest, foundLargest = v, true
		}
		if v.Width >= width && (!found || v.Width < best.Width) {
			best, found = v, true
		}
	}
	if found {
		return best, true
	}
	return largest, foundLargest
}

// acceptsImageType reports whether an Accept header lists mime with a non-zero
// quality. It is a deliberate subset of RFC 9110 content negotiation: it does
// not rank types beyond the q=0 refusal.
func acceptsImageType(accept, mime string) bool {
	for _, item := range strings.Split(accept, ",") {
		typ, params, _ := strings.Cut(item, ";")
		if !asciiEqualFold(strings.TrimSpace(typ), mime) {
			continue
		}
		return !refusedByQuality(params)
	}
	return false
}

// refusedByQuality reports whether the media-range parameters carry q=0 (any
// spelling such as 0, 0.0 or 0.000).
func refusedByQuality(params string) bool {
	for _, p := range strings.Split(params, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(p), "=")
		if !ok || !asciiEqualFold(strings.TrimSpace(name), "q") {
			continue
		}
		return strings.Trim(strings.TrimSpace(value), "0.") == ""
	}
	return false
}

// quoteField wraps s in double quotes for an error message. It avoids
// strconv.Quote, whose Unicode tables would link into every client.
func quoteField(s string) string {
	return "\"" + s + "\""
}

// asciiEqualFold compares two ASCII strings case-insensitively. strings.EqualFold
// would link the Unicode case tables into every client.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
