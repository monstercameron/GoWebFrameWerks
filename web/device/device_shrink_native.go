//go:build !js || !wasm

package device

import "context"

// shrink has no browser to decode with: it only recognises a picture that needs
// no work.
func (f File) shrink(_ context.Context, o ShrinkOptions) (File, error) {
	info, err := readImageInfo(func(off int64, n int) ([]byte, error) {
		start := min(off, int64(len(f.data)))
		return f.data[start:min(start+int64(n), int64(len(f.data)))], nil
	})
	if err != nil {
		return File{}, err
	}
	if info.w > 0 && max(info.w, info.h) <= o.MaxEdge {
		return f, nil
	}
	return File{}, ErrUnavailable
}

// resizeImage has no browser that could write the picture again.
func resizeImage(context.Context, string, []byte, ResizeOptions) (Image, error) {
	return Image{}, ErrUnavailable
}
