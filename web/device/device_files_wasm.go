//go:build js && wasm

package device

import (
	"bytes"
	"context"
	"io"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
)

type filePlatform struct {
	jsVal js.Value
	isJS  bool
}

func (p filePlatform) hasJS() bool {
	return p.isJS && !p.jsVal.IsUndefined() && !p.jsVal.IsNull()
}

func (p filePlatform) readBytes(ctx context.Context) ([]byte, error) {
	if !p.hasJS() {
		return nil, ErrUnavailable
	}
	devhook.AssertNotInEventDispatch(ctx, "device.File.Bytes")
	if jsutil.InEventDispatch(ctx) {
		return nil, jsutil.ErrBlockingInEventHandler
	}
	bufVal, err := awaitPromise(ctx, p.jsVal.Call("arrayBuffer"))
	if err != nil {
		return nil, err
	}
	u8 := js.Global().Get("Uint8Array").New(bufVal)
	out := make([]byte, u8.Get("byteLength").Int())
	if len(out) > 0 {
		js.CopyBytesToGo(out, u8)
	}
	return out, nil
}

func (p filePlatform) reader(f File) io.Reader {
	if p.hasJS() {
		return &jsFileReader{file: f}
	}
	return bytes.NewReader(f.data)
}

func (p filePlatform) jsBlob() (any, bool) {
	if !p.hasJS() {
		return nil, false
	}
	return p.jsVal, true
}

type jsFileReader struct {
	file File
	r    *bytes.Reader
	err  error
}

func (r *jsFileReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if r.r == nil {
		data, err := r.file.Bytes(context.Background())
		if err != nil {
			r.err = err
			return 0, err
		}
		r.r = bytes.NewReader(data)
	}
	return r.r.Read(p)
}

func filesFromRaw(raw any) []File {
	switch v := raw.(type) {
	case nil:
		return nil
	case []File:
		if len(v) == 0 {
			return nil
		}
		out := make([]File, len(v))
		copy(out, v)
		return out
	case js.Value:
		if v.IsUndefined() || v.IsNull() {
			return nil
		}
		lenVal := v.Get("length")
		if lenVal.Type() != js.TypeNumber {
			return nil
		}
		n := lenVal.Int()
		if n <= 0 {
			return nil
		}
		out := make([]File, 0, n)
		for i := 0; i < n; i++ {
			item := v.Index(i)
			if item.IsUndefined() || item.IsNull() {
				continue
			}
			out = append(out, File{
				Name:         wasmel.JSString(item.Get("name")),
				Type:         wasmel.JSString(item.Get("type")),
				Size:         int64(wasmel.JSFloat(item.Get("size"))),
				LastModified: int64(wasmel.JSFloat(item.Get("lastModified"))),
				native:       filePlatform{jsVal: item, isJS: true},
			})
		}
		return out
	default:
		return nil
	}
}

// filesFromDropEvent reads dataTransfer.files from a drop event, falling back to
// clipboardData.files for paste events.
func filesFromDropEvent(ev h.Event) []File {
	event, ok := ev.Raw()
	if !ok {
		return nil
	}
	if event.Type() != js.TypeObject {
		return nil
	}
	transfer := event.Get("dataTransfer")
	if transfer.IsUndefined() || transfer.IsNull() {
		transfer = event.Get("clipboardData")
	}
	if transfer.IsUndefined() || transfer.IsNull() {
		return nil
	}
	return filesFromRaw(transfer.Get("files"))
}

// DownloadBlob initiates a Strict-CSP-safe browser file download using Blob,
// URL.createObjectURL, an anchor element with the download attribute, and
// URL.revokeObjectURL.
func DownloadBlob(ctx context.Context, filename, mimeType string, data []byte) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() || doc.Get("createElement").Type() != js.TypeFunction {
		return ErrUnavailable
	}
	blobCtor := js.Global().Get("Blob")
	if blobCtor.Type() != js.TypeFunction {
		return ErrUnavailable
	}
	urlAPI := js.Global().Get("URL")
	if urlAPI.IsUndefined() || urlAPI.IsNull() ||
		urlAPI.Get("createObjectURL").Type() != js.TypeFunction ||
		urlAPI.Get("revokeObjectURL").Type() != js.TypeFunction {
		return ErrUnavailable
	}

	safeName := sanitizeDownloadFilename(filename)
	mime := normalizeDownloadMimeType(mimeType)

	u8 := js.Global().Get("Uint8Array").New(len(data))
	if len(data) > 0 {
		js.CopyBytesToJS(u8, data)
	}
	parts := js.Global().Get("Array").New(1)
	parts.SetIndex(0, u8)
	opts := js.Global().Get("Object").New()
	opts.Set("type", mime)

	blob := blobCtor.New(parts, opts)
	objURL := urlAPI.Call("createObjectURL", blob)
	defer func() {
		setTimeout := js.Global().Get("setTimeout")
		if setTimeout.Type() == js.TypeFunction {
			var revokeFn js.Func
			revokeFn = js.FuncOf(func(_ js.Value, _ []js.Value) any {
				defer revokeFn.Release()
				urlAPI.Call("revokeObjectURL", objURL)
				return nil
			})
			setTimeout.Invoke(revokeFn, 1000)
		} else {
			urlAPI.Call("revokeObjectURL", objURL)
		}
	}()

	a := doc.Call("createElement", "a")
	a.Set("href", objURL)
	a.Set("download", safeName)
	a.Set("rel", "noopener")
	a.Set("hidden", true)

	body := doc.Get("body")
	attached := !body.IsUndefined() && !body.IsNull() && body.Get("appendChild").Type() == js.TypeFunction
	if attached {
		body.Call("appendChild", a)
	}
	a.Call("click")
	if attached && body.Get("removeChild").Type() == js.TypeFunction {
		body.Call("removeChild", a)
	}
	return nil
}
