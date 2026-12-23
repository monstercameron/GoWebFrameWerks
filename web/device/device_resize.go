package device

import (
	"context"
	"errors"
)

var (
	errResizeMaxEdge = errors.New("device: ResizeOptions.MaxEdge must be greater than 0")
	errResizeQuality = errors.New("device: ResizeOptions.Quality must be between 0 and 1")
	errResizeMatte   = errors.New("device: ResizeOptions.Matte is not a CSS color")
)

const (
	defaultResizeType    = "image/jpeg"
	defaultResizeQuality = 0.85
)

// ResizeOptions configures ResizeImage.
type ResizeOptions struct {
	// MaxEdge is the longest side of the result in pixels. It is required:
	// ResizeImage returns an error when it is 0 or negative. A smaller picture
	// keeps its size.
	MaxEdge int
	// Type is the type of the result: image/jpeg, image/webp or image/png. Empty
	// is image/jpeg. When the browser cannot write the type (Safari cannot write
	// image/webp), the result is a JPEG, or a PNG if the picture has transparent
	// pixels, so read the type from the returned Image.
	Type string
	// Quality goes from 0 to 1 and applies to JPEG and WebP. 0 is 0.85.
	// ResizeImage returns an error for any value outside that range.
	Quality float64
	// Matte is the CSS color behind transparent pixels when Type is image/jpeg,
	// which has none, for example "#f4f4f4". Empty is white.
	Matte string
}

func (o ResizeOptions) validate() error {
	if o.MaxEdge <= 0 {
		return errResizeMaxEdge
	}
	// The negated form also rejects NaN.
	if !(o.Quality >= 0 && o.Quality <= 1) {
		return errResizeQuality
	}
	return nil
}

// Image is a picture made by ResizeImage.
type Image struct {
	// Data is the encoded picture.
	Data []byte
	// Type is its MIME type, for example image/jpeg.
	Type string
	// Width and Height are its size in pixels, as it is shown.
	Width, Height int
}

// ImageResizeProvider supplies the results of ResizeImage. Attach one to a
// context with WithImageResizeProvider, for example to test how a page shows a
// picture or an error.
type ImageResizeProvider interface {
	ResizeImage(ctx context.Context, mimeType string, data []byte, o ResizeOptions) (Image, error)
}

type imageResizeProviderCtxKey struct{}

// WithImageResizeProvider attaches p to ctx so ResizeImage delegates to p, in
// the browser too. Passing a nil ctx starts from context.Background().
func WithImageResizeProvider(ctx context.Context, p ImageResizeProvider) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, imageResizeProviderCtxKey{}, p)
}

// ResizeImage makes a picture the app holds as bytes ready to keep: upright, no
// side longer than o.MaxEdge, and written again as o.Type. This always drops
// the metadata, such as the place a photo was taken, also when the picture is
// small enough already. Only the first frame of an animation is left.
//
// For a file the person has just chosen, File.Shrink does not need the bytes in
// Wasm memory. It returns a small picture unchanged, with its metadata.
//
// The error matches ErrUnsupportedType when the browser cannot read data as a
// picture, for example HEIC outside Safari, and ErrUnavailable when there is no
// browser to do the work, as on native builds. A provider from
// WithImageResizeProvider replaces the browser in tests. ResizeImage waits for
// the browser, so call it from app.Go and not inside an event handler.
func ResizeImage(ctx context.Context, mimeType string, data []byte, o ResizeOptions) (Image, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Image{}, err
	}
	if err := o.validate(); err != nil {
		return Image{}, err
	}
	if p, ok := ctx.Value(imageResizeProviderCtxKey{}).(ImageResizeProvider); ok && p != nil {
		return p.ResizeImage(ctx, mimeType, data, o)
	}
	return resizeImage(ctx, mimeType, data, o)
}
