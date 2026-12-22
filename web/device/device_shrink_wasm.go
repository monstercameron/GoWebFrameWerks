//go:build js && wasm

package device

import (
	"context"
	"errors"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
)

var errShrinkEncode = errors.New("device: the browser could not write the smaller picture")

func (f File) shrink(ctx context.Context, o ShrinkOptions) (File, error) {
	devhook.AssertNotInEventDispatch(ctx, "device.File.Shrink")
	if jsutil.InEventDispatch(ctx) {
		return File{}, jsutil.ErrBlockingInEventHandler
	}
	blob, err := f.browserBlob()
	if err != nil {
		return File{}, err
	}
	header := blobHeader{ctx: ctx, blob: blob}
	info, err := readImageInfo(header.at)
	if err != nil {
		return File{}, err
	}
	if info.w > 0 && max(info.w, info.h) <= o.MaxEdge {
		return f, nil
	}

	bitmap, err := decodeForShrink(ctx, blob, info, o.MaxEdge)
	if err != nil {
		return File{}, err
	}
	defer closeBitmap(bitmap)
	bw, bh := bitmap.Get("width").Int(), bitmap.Get("height").Int()
	if info.w == 0 && max(bw, bh) <= o.MaxEdge {
		return f, nil // the header did not give the size, but the decoder did
	}

	srcType := info.typ
	if srcType == "" {
		srcType = normalizeImageType(f.Type)
	}
	want := normalizeImageType(o.Type)
	if want == "" {
		switch srcType {
		case "image/jpeg", "image/png", "image/webp":
			want = srcType
		}
	}

	c, err := drawUpright(bitmap, info.orient, o.MaxEdge, want == "image/jpeg")
	if err != nil {
		return File{}, err
	}
	defer c.release()
	closeBitmap(bitmap) // the encoder does not need it, so free its pixels now

	out, err := c.encodeAs(ctx, want, o.Quality, srcType != "image/jpeg")
	if err != nil {
		return File{}, err
	}
	res := File{
		Name:         f.Name,
		Type:         out.Get("type").String(),
		Size:         int64(out.Get("size").Float()),
		LastModified: f.LastModified,
		native:       filePlatform{jsVal: out, isJS: true},
	}
	if res.Type != srcType {
		res.Name = shrunkName(f.Name, res.Type)
	}
	return res, nil
}

// browserBlob returns the file's Blob, and makes one for a memory file.
func (f File) browserBlob() (js.Value, error) {
	if f.native.hasJS() {
		return f.native.jsVal, nil
	}
	u8 := js.Global().Get("Uint8Array").New(len(f.data))
	js.CopyBytesToJS(u8, f.data)
	return newImageBlob(f.Type, u8)
}

func newImageBlob(typ string, parts ...any) (js.Value, error) {
	ctor, err := safeGetJS(nil, "Blob")
	if err != nil {
		return js.Undefined(), err
	}
	return safeNewDeviceJS(ctor, parts, map[string]any{"type": typ})
}

// blobHeader reads small parts of a Blob and keeps the last one, so a header
// normally costs one read.
type blobHeader struct {
	ctx  context.Context // lives only as long as one Shrink call
	blob js.Value
	off  int64
	buf  []byte
	full bool // buf reaches the end of the blob
}

func (r *blobHeader) at(off int64, n int) ([]byte, error) {
	const chunk = 64 << 10
	end := off + int64(n)
	if r.buf == nil || off < r.off || end > r.off+int64(len(r.buf)) && !r.full {
		size := max(n, chunk)
		part, err := safeCallDeviceJS(r.blob, "slice", float64(off), float64(off+int64(size)))
		if err != nil {
			return nil, err
		}
		buf, err := filePlatform{jsVal: part, isJS: true}.readBytes(r.ctx)
		if err != nil {
			return nil, err
		}
		r.off, r.buf, r.full = off, buf, len(buf) < size
	}
	start := min(off-r.off, int64(len(r.buf)))
	return r.buf[start:min(end-r.off, int64(len(r.buf)))], nil
}

// decodeForShrink decodes blob, at the target size when the header gave the
// stored size. Only the longer side is passed, so the browser keeps the shape.
//
// A rotated JPEG is decoded from a Blob that has the file's data but says
// "upright", and drawUpright does the rotation. So it does not matter whether a
// browser counts the requested size before or after the EXIF rotation.
func decodeForShrink(ctx context.Context, blob js.Value, info imageInfo, edge int) (js.Value, error) {
	if info.orient > 1 {
		upright := []byte{0, 1}
		if info.order == littleEndian {
			upright = []byte{1, 0}
		}
		u8 := js.Global().Get("Uint8Array").New(2)
		js.CopyBytesToJS(u8, upright)
		head, err := safeCallDeviceJS(blob, "slice", 0, float64(info.orientAt))
		if err != nil {
			return js.Undefined(), err
		}
		tail, err := safeCallDeviceJS(blob, "slice", float64(info.orientAt+2))
		if err != nil {
			return js.Undefined(), err
		}
		if blob, err = newImageBlob(info.typ, head, u8, tail); err != nil {
			return js.Undefined(), err
		}
	}
	args := []any{blob}
	if info.w > 0 {
		side := "resizeWidth"
		if info.h > info.w {
			side = "resizeHeight"
		}
		args = append(args, map[string]any{side: edge, "resizeQuality": "high"})
	}
	p, err := safeCallDeviceJS(js.Global(), "createImageBitmap", args...)
	if err != nil {
		return js.Undefined(), err
	}
	bitmap, err := awaitPromise(ctx, p)
	if err == nil {
		return bitmap, nil
	}
	if ctx.Err() != nil {
		// The browser cannot stop decoding. Free the pixels when it is done.
		go func() {
			if late, lateErr := awaitPromise(context.Background(), p); lateErr == nil {
				closeBitmap(late)
			}
		}()
		return js.Undefined(), ctx.Err()
	}
	return js.Undefined(), errors.Join(ErrUnsupportedType, err)
}

// closeBitmap frees the pixels of an ImageBitmap. Closing twice does nothing.
func closeBitmap(bitmap js.Value) {
	// A browser without close frees the bitmap with the garbage collector.
	_, _ = safeCallDeviceJS(bitmap, "close")
}

// shrinkCanvas is a 2D canvas that is in no document. It needs no
// Content-Security-Policy source.
type shrinkCanvas struct {
	el, ctx2d js.Value
	w, h      int
}

func newShrinkCanvas(w, h int) (c shrinkCanvas, err error) {
	c = shrinkCanvas{w: w, h: h}
	// Some browsers have OffscreenCanvas but give it no 2D context.
	if ctor, getErr := safeGetJS(nil, "OffscreenCanvas"); getErr == nil && ctor.Type() == js.TypeFunction {
		if c.el, err = safeNewDeviceJS(ctor, w, h); err == nil && hasJSFunction(c.el, "convertToBlob") {
			if c.ctx2d, err = safeCallDeviceJS(c.el, "getContext", "2d"); err == nil && c.ctx2d.Truthy() {
				return c, nil
			}
		}
	}
	doc, err := documentGlobalSafe()
	if err != nil {
		return c, err
	}
	if c.el, err = safeCallDeviceJS(doc, "createElement", "canvas"); err != nil {
		return c, err
	}
	c.el.Set("width", w)
	c.el.Set("height", h)
	if c.ctx2d, err = safeCallDeviceJS(c.el, "getContext", "2d"); err != nil {
		return c, err
	}
	if !c.ctx2d.Truthy() {
		return c, ErrUnavailable
	}
	return c, nil
}

// release frees the pixels now. Safari limits the memory of all canvases
// together and is slow to collect them.
func (c shrinkCanvas) release() {
	c.el.Set("width", 0)
	c.el.Set("height", 0)
}

// drawUpright draws bitmap on a new canvas that fits edge, turned by the EXIF
// orientation. A browser that ignored the requested size is scaled here. White
// goes under a picture for a type without transparency, which would be black.
func drawUpright(bitmap js.Value, orient, edge int, white bool) (c shrinkCanvas, err error) {
	dw, dh := fitEdge(bitmap.Get("width").Int(), bitmap.Get("height").Int(), edge)
	w, h := dw, dh
	if orient >= 5 {
		w, h = dh, dw
	}
	if c, err = newShrinkCanvas(w, h); err != nil {
		return c, err
	}
	defer func() {
		if r := recover(); r != nil {
			c.release()
			err = panicValToDeviceError(r)
		}
	}()
	if white {
		c.ctx2d.Set("fillStyle", "#fff")
		c.ctx2d.Call("fillRect", 0, 0, w, h)
	}
	c.ctx2d.Set("imageSmoothingQuality", "high")
	switch orient {
	case 2:
		c.ctx2d.Call("setTransform", -1, 0, 0, 1, w, 0)
	case 3:
		c.ctx2d.Call("setTransform", -1, 0, 0, -1, w, h)
	case 4:
		c.ctx2d.Call("setTransform", 1, 0, 0, -1, 0, h)
	case 5:
		c.ctx2d.Call("setTransform", 0, 1, 1, 0, 0, 0)
	case 6:
		c.ctx2d.Call("setTransform", 0, 1, -1, 0, w, 0)
	case 7:
		c.ctx2d.Call("setTransform", 0, -1, -1, 0, w, h)
	case 8:
		c.ctx2d.Call("setTransform", 0, -1, 1, 0, 0, h)
	}
	c.ctx2d.Call("drawImage", bitmap, 0, 0, dw, dh)
	return c, nil
}

// encodeAs writes the canvas as want. When want is empty or the browser cannot
// write it, the result is a JPEG, or a PNG if the picture has transparent
// pixels. mayHaveAlpha is false when the source cannot have any.
func (c shrinkCanvas) encodeAs(ctx context.Context, want string, quality float64, mayHaveAlpha bool) (js.Value, error) {
	var blob js.Value
	if want != "" {
		var err error
		if blob, err = c.encode(ctx, want, quality); err != nil {
			return js.Undefined(), err
		}
		// A canvas does not report a type it cannot write: it writes a PNG.
		if blob.Get("type").String() == want {
			return blob, nil
		}
	}
	if !mayHaveAlpha || !c.hasAlpha() {
		return c.encode(ctx, "image/jpeg", quality)
	}
	if blob.Truthy() && blob.Get("type").String() == "image/png" {
		return blob, nil
	}
	return c.encode(ctx, "image/png", 0)
}

func (c shrinkCanvas) encode(ctx context.Context, typ string, quality float64) (js.Value, error) {
	var p js.Value
	var err error
	if hasJSFunction(c.el, "convertToBlob") {
		opts := map[string]any{"type": typ}
		if quality > 0 {
			opts["quality"] = quality
		}
		p, err = safeCallDeviceJS(c.el, "convertToBlob", opts)
	} else {
		p, err = c.toBlob(typ, quality)
	}
	if err != nil {
		return js.Undefined(), err
	}
	blob, err := awaitPromise(ctx, p)
	if err != nil {
		return js.Undefined(), err
	}
	if !blob.Truthy() {
		return js.Undefined(), errShrinkEncode
	}
	return blob, nil
}

// toBlob wraps HTMLCanvasElement.toBlob, which takes a callback, in a Promise.
func (c shrinkCanvas) toBlob(typ string, quality float64) (js.Value, error) {
	var callErr error
	executor := js.FuncOf(func(_ js.Value, settle []js.Value) any {
		var done js.Func
		done = js.FuncOf(func(_ js.Value, args []js.Value) any {
			done.Release()
			settle[0].Invoke(args[0])
			return nil
		})
		args := []any{done, typ}
		if quality > 0 {
			args = append(args, quality)
		}
		if _, callErr = safeCallDeviceJS(c.el, "toBlob", args...); callErr != nil {
			done.Release()
		}
		return nil
	})
	defer executor.Release() // a Promise calls its executor before New returns
	p, err := safeNewDeviceJS(js.Global().Get("Promise"), executor)
	return p, errors.Join(err, callErr)
}

// hasAlpha reports whether a pixel is not fully opaque. It reads the canvas in
// strips, so the picture is never in Wasm memory as a whole.
func (c shrinkCanvas) hasAlpha() bool {
	const strip = 256 << 10
	rows := max(1, strip/(c.w*4))
	buf := make([]byte, c.w*4*rows)
	for y := 0; y < c.h; y += rows {
		n := min(rows, c.h-y)
		data, err := safeCallDeviceJS(c.ctx2d, "getImageData", 0, y, c.w, n)
		if err != nil {
			return true // cannot tell, so keep what may be there
		}
		got := js.CopyBytesToGo(buf, data.Get("data"))
		for i := 3; i < got; i += 4 {
			if buf[i] != 0xff {
				return true
			}
		}
	}
	return false
}
