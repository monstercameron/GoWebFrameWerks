package device

import (
	"context"
	"errors"
	"strings"
)

var (
	errShrinkMaxEdge = errors.New("device: ShrinkOptions.MaxEdge must be greater than 0")
	errShrinkQuality = errors.New("device: ShrinkOptions.Quality must be between 0 and 1")
)

// ShrinkOptions configures File.Shrink.
type ShrinkOptions struct {
	// MaxEdge is the longest side of the result in pixels. It is required:
	// Shrink returns an error when it is 0 or negative.
	MaxEdge int
	// Type is the type of the smaller picture: image/jpeg, image/webp or
	// image/png. Empty keeps the type of the file when the browser can write it.
	// When the browser cannot write the type (Safari cannot write image/webp),
	// the result is a JPEG, or a PNG if the picture has transparent pixels, so
	// read the type from the returned File.
	Type string
	// Quality goes from 0 to 1 and applies to JPEG and WebP. 0 is the browser's
	// default. Shrink returns an error for any value outside that range.
	Quality float64
}

func (o ShrinkOptions) validate() error {
	if o.MaxEdge <= 0 {
		return errShrinkMaxEdge
	}
	// The negated form also rejects NaN.
	if !(o.Quality >= 0 && o.Quality <= 1) {
		return errShrinkQuality
	}
	return nil
}

// Shrink returns a smaller copy of a picture, turned upright, whose longest
// side is o.MaxEdge pixels. The browser does the work: only the header of the
// file is copied into Go, so a large photo does not grow Wasm memory. The
// result holds a browser Blob, so PreviewURL and JSBlob work on it.
//
// Shrink returns f itself, unchanged, when no side is longer than o.MaxEdge.
// Type and Quality have no effect then, and the file keeps its metadata, such
// as the place a photo was taken. A smaller copy has no such metadata, and only
// the first frame of an animation. ResizeImage always drops the metadata.
//
// The error matches ErrUnsupportedType when the browser cannot read the file as
// a picture, for example HEIC outside Safari. Like Bytes, Shrink waits for the
// browser, so call it from app.Go and not inside an event handler. On native
// builds it returns f when the picture is small enough and ErrUnavailable
// otherwise.
func (f File) Shrink(ctx context.Context, o ShrinkOptions) (File, error) {
	if err := ctx.Err(); err != nil {
		return File{}, err
	}
	if err := o.validate(); err != nil {
		return File{}, err
	}
	return f.shrink(ctx, o)
}

// normalizeImageType lowers a MIME type and drops its parameters.
func normalizeImageType(t string) string {
	t, _, _ = strings.Cut(t, ";")
	t = strings.ToLower(strings.TrimSpace(t))
	if t == "image/jpg" {
		return "image/jpeg"
	}
	return t
}

// shrunkName gives name the extension of typ. It returns name unchanged when it
// is empty or already has a fitting extension.
func shrunkName(name, typ string) string {
	var exts []string
	switch typ {
	case "image/jpeg":
		exts = []string{"jpg", "jpeg", "jpe", "jfif"}
	case "image/png":
		exts = []string{"png"}
	case "image/webp":
		exts = []string{"webp"}
	}
	if name == "" || len(exts) == 0 {
		return name
	}
	base := name
	if i := strings.LastIndexByte(name, '.'); i > 0 && isFileExt(name[i+1:]) {
		for _, e := range exts {
			if strings.EqualFold(name[i+1:], e) {
				return name
			}
		}
		base = name[:i]
	}
	return base + "." + exts[0]
}

func isFileExt(s string) bool {
	if len(s) == 0 || len(s) > 5 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		if (c < 'a' || c > 'z') && (s[i] < '0' || s[i] > '9') {
			return false
		}
	}
	return true
}

// fitEdge scales w and h down so that the longer one is at most edge.
func fitEdge(w, h, edge int) (int, int) {
	long := max(w, h)
	if long <= edge {
		return w, h
	}
	scale := float64(edge) / float64(long)
	return max(1, int(float64(w)*scale+0.5)), max(1, int(float64(h)*scale+0.5))
}
