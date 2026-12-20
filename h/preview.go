package h

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// PreviewURL names a short-lived browser URL for a file the framework already
// holds, so an application can show a dropped or pasted image. It is sealed:
// its only field is unexported, so application code cannot build one from a
// string, and sanitize.URL still rejects a string blob: or data: URL. The zero
// value, and every value on native targets, renders no src attribute.
//
// On js/wasm a PreviewURL is created once with URL.createObjectURL and revoked
// with URL.revokeObjectURL when the rx.Owner of the creating context is
// disposed, so create it in the scope that shows it. Pages served with a
// Content-Security-Policy need an img-src that allows blob: URLs; see
// app.WithImagePreviews.
type PreviewURL struct {
	url string
}

// PreviewSource is a file whose content the framework holds as a browser Blob:
// EventFile and device.File satisfy it.
type PreviewSource interface {
	JSBlob() (any, bool)
}

// IsZero reports whether p names no URL, which is always true on native targets.
func (p PreviewURL) IsZero() bool { return p.url == "" }

// NewPreviewURL creates the preview URL of src, owned by the rx.Owner in ctx.
// It returns the zero value on native targets, when src holds no browser Blob,
// when the Blob is not a Blob or File, and when ctx has no owner (nothing
// could revoke the URL).
func NewPreviewURL(ctx context.Context, src PreviewSource) PreviewURL {
	if src == nil {
		return PreviewURL{}
	}
	blob, ok := src.JSBlob()
	if !ok {
		return PreviewURL{}
	}
	return PreviewURL{url: createPreviewURL(ctx, blob)}
}

// PreviewURL creates the preview URL of the file, owned by the rx.Owner in
// ctx. See NewPreviewURL.
func (f EventFile) PreviewURL(ctx context.Context) PreviewURL { return NewPreviewURL(ctx, f) }

// SrcPreview sets the src attribute to a preview URL. The zero value sets no
// attribute.
func SrcPreview(p PreviewURL) Item {
	if p.url == "" {
		return nil
	}
	return view.Attr{Name: "src", Value: p.url, Set: true, BypassURLSanitize: true}
}

// ImagePreview builds an <img> that shows a preview URL, with loading and
// decoding defaults like Image. alt is always emitted. The zero value builds
// an <img> without a src attribute.
func ImagePreview(p PreviewURL, alt string, opts ...ImageOption) Node {
	var cfg imageConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	items := make([]Item, 0, 6+len(cfg.items))
	items = append(items, SrcPreview(p), Alt(alt))
	if cfg.width > 0 {
		items = append(items, Width(strconv.Itoa(cfg.width)))
	}
	if cfg.height > 0 {
		items = append(items, Height(strconv.Itoa(cfg.height)))
	}
	items = append(items, strAttr("decoding", "async"))
	items = append(items, cfg.items...)
	return elem("img", items...)
}
