package h

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// ImageFallback renders a picture from the fw-images.json manifest m: one
// <source> per modern format the build produced (avif, then webp), each with a
// srcset of its widths, and an <img> whose src and srcset use the universal
// fallback, jpeg or png when the source has alpha. Every URL comes from the
// manifest, so each candidate names a file the build wrote.
//
// A source the manifest does not list renders as a plain <img> with the
// original src, because nothing says which files exist. When m is nil the
// option does nothing. Loading, decoding, fetch priority, sizes, blur and
// ImageItems still apply. Width and height default to the picture's intrinsic
// size from the manifest, unless ImageSize is given. ImageWidths and
// ImageFormats are ignored for a listed source, because the manifest decides
// the candidates.
func ImageFallback(m *ImageManifest) ImageOption {
	return func(cfg *imageConfig) {
		cfg.manifest = m
		cfg.renderManifest = imageFromManifest
	}
}

// imageFromManifest renders the <picture> for a listed source. It reports false
// when the source is not listed, or when its entry has no universal fallback
// variant at full width, which fw build never produces; the caller then renders
// a plain <img>.
func imageFromManifest(cfg *imageConfig, src, alt string) (Node, bool) {
	e, ok := cfg.manifest.Lookup(src)
	if !ok {
		return nil, false
	}
	universal := "jpeg"
	if e.Alpha {
		universal = "png"
	}
	fallback, ok := e.fullWidthVariant(universal)
	if !ok {
		return nil, false
	}

	var sources []Item
	for _, format := range []string{"avif", "webp"} {
		variants := e.variantsOf(format)
		if len(variants) == 0 {
			continue
		}
		srcset := manifestSrcset(variants)
		if srcset == "" {
			continue
		}
		sourceItems := make([]Item, 0, 3)
		sourceItems = append(sourceItems, Type(imageFormatMIME(format)), strAttr("srcset", srcset))
		if cfg.sizes != "" {
			sourceItems = append(sourceItems, strAttr("sizes", cfg.sizes))
		}
		sources = append(sources, elem("source", sourceItems...))
	}

	width, height := cfg.width, cfg.height
	if width <= 0 {
		width = e.Width
	}
	if height <= 0 {
		height = e.Height
	}

	loading, decoding := cfg.loading, cfg.decoding
	if loading == "" {
		loading = "lazy"
	}
	if decoding == "" {
		decoding = "async"
	}
	imgItems := make([]Item, 0, 12+len(cfg.items))
	imgItems = append(imgItems,
		strAttr("src", "/"+fallback.File),
		Alt(alt),
		Width(strconv.Itoa(width)),
		Height(strconv.Itoa(height)),
		strAttr("loading", loading),
		strAttr("decoding", decoding),
	)
	if cfg.fetchPrio != "" {
		imgItems = append(imgItems, strAttr("fetchpriority", cfg.fetchPrio))
	}
	if srcset := manifestSrcset(e.variantsOf(universal)); srcset != "" {
		imgItems = append(imgItems, strAttr("srcset", srcset))
	}
	if cfg.sizes != "" {
		imgItems = append(imgItems, strAttr("sizes", cfg.sizes))
	}
	if cfg.blurDataURL != "" {
		imgItems = append(imgItems, strAttr("data-fw-blur", cfg.blurDataURL))
	}
	imgItems = append(imgItems, cfg.items...)
	img := elem("img", imgItems...)

	if len(sources) == 0 {
		return img, true
	}
	return elem("picture", append(sources, img)...), true
}

// variantsOf returns the variants of one format, sorted by ascending width.
// It insertion-sorts by hand: sort.Slice would link reflectlite into every
// client that renders a picture.
func (e ImageEntry) variantsOf(format string) []ImageVariant {
	var out []ImageVariant
	for _, v := range e.Variants {
		if v.Format != format {
			continue
		}
		i := len(out)
		out = append(out, v)
		for i > 0 && out[i-1].Width > v.Width {
			out[i] = out[i-1]
			i--
		}
		out[i] = v
	}
	return out
}

// fullWidthVariant returns the variant of one format at the picture's intrinsic width.
func (e ImageEntry) fullWidthVariant(format string) (ImageVariant, bool) {
	for _, v := range e.Variants {
		if v.Format == format && v.Width == e.Width {
			return v, true
		}
	}
	return ImageVariant{}, false
}

// manifestSrcset builds a width descriptor list for variants that are already
// sorted by width. Each candidate passes through sanitize.URL and the srcset
// escaping that the other image paths use.
func manifestSrcset(variants []ImageVariant) string {
	if len(variants) == 0 {
		return ""
	}
	var raw []byte
	for _, v := range variants {
		safe, ok := sanitize.URL("/" + v.File)
		if !ok || safe == "" {
			continue
		}
		if len(raw) > 0 {
			raw = append(raw, ", "...)
		}
		raw = append(raw, escapeSrcsetURL(safe)...)
		raw = append(raw, ' ')
		raw = strconv.AppendInt(raw, int64(v.Width), 10)
		raw = append(raw, 'w')
	}
	return sanitize.Srcset(string(raw))
}
