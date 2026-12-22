//go:build js && wasm

package device

import (
	"context"
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// openTabCheckMillis is how often OpenBlob looks whether its tab was closed. It
// is also the shortest life of the URL, which leaves a slow tab time to load.
const openTabCheckMillis = 60_000

// blobSource hands a Blob made here to h.NewPreviewURL.
type blobSource struct{ blob js.Value }

func (s blobSource) JSBlob() (any, bool) { return s.blob, true }

// PreviewBytes makes a preview of a picture the app holds as bytes, for
// h.ImagePreview or h.SrcPreview. The rx.Owner in ctx owns the URL and revokes
// it when it is disposed.
//
// mimeType must be exactly image/png, image/jpeg, image/gif, image/webp or
// image/avif, and data must start like that type. For anything else, and
// without an owner in ctx, the result is the zero value: check it with IsZero.
// A development build (-tags fwdev) also logs why. The page's
// Content-Security-Policy must allow blob: pictures; see app.WithImagePreviews.
func PreviewBytes(ctx context.Context, mimeType string, data []byte) h.PreviewURL {
	if !showable(mimeType, data, false) {
		devhook.Warn("device: no preview: the type is not a supported picture type, or the bytes do not match it")
		return h.PreviewURL{}
	}
	if _, ok := rx.OwnerFromContext(ctx); !ok {
		devhook.Warn("device: no preview: the context has no owner to revoke the URL")
		return h.PreviewURL{}
	}
	blob, err := newBlob("", mimeType, data)
	if err != nil {
		devhook.Warn("device: no preview: " + err.Error())
		return h.PreviewURL{}
	}
	return h.NewPreviewURL(ctx, blobSource{blob})
}

// OpenBlob shows data in a new browser tab, without a download.
//
// mimeType must be exactly application/pdf, image/png, image/jpeg, image/gif,
// image/webp or image/avif, and data must start like that type; otherwise
// OpenBlob returns ErrUnsupportedType. A blob URL has the app's own origin, so
// types a browser would run, such as HTML and SVG, are never opened. The new
// tab has no window.opener.
//
// Call it after a press. The bytes may arrive a moment later, because browsers
// allow a new tab for a few seconds after the press; after that, or when a
// popup blocker stops it, OpenBlob returns ErrBlocked. OpenBlob does not wait
// for the tab to load, so it may run inside an event handler.
//
// name is the file name the browser may offer when the person saves the file.
// The URL stays valid until the tab is closed or the app's page goes away. It
// does not depend on ctx, so the tab outlives the view that opened it.
func OpenBlob(ctx context.Context, name, mimeType string, data []byte) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if !showable(mimeType, data, true) {
		return ErrUnsupportedType
	}
	win := js.Global()
	if !hasJSFunction(win, "open") {
		return ErrUnavailable
	}
	urlAPI, err := safeGetJS(nil, "URL")
	if err != nil {
		return err
	}
	blob, err := newBlob(sanitizeDownloadFilename(name), mimeType, data)
	if err != nil {
		return err
	}
	objURL, err := safeCallDeviceJS(urlAPI, "createObjectURL", blob)
	if err != nil {
		return err
	}
	revoke := func() { _, _ = safeCallDeviceJS(urlAPI, "revokeObjectURL", objURL) } // nothing to do if it fails

	// With the "noopener" feature window.open always returns null, which would
	// hide a blocked tab. So open an empty tab, cut its opener, then load the file.
	tab, err := safeCallDeviceJS(win, "open", "", "_blank")
	if err != nil {
		revoke()
		return err
	}
	if !tab.Truthy() || tab.Get("closed").Truthy() {
		revoke()
		return ErrBlocked
	}
	if err := loadWithoutOpener(tab, objURL); err != nil {
		_, _ = safeCallDeviceJS(tab, "close") // best effort: err is what matters
		revoke()
		return err
	}
	revokeWhenClosed(tab, revoke)
	return nil
}

func loadWithoutOpener(tab, objURL js.Value) error {
	if err := safeSetJS(tab, "opener", nil); err != nil {
		return err
	}
	loc, err := safeGetJS(tab, "location")
	if err != nil {
		return err
	}
	_, err = safeCallDeviceJS(loc, "replace", objURL)
	return err
}

// revokeWhenClosed keeps the URL while the tab is open, so that a slow load, a
// reload and the PDF viewer's save button all work. A tab sends no event to the
// page that opened it, so a timer looks at it.
func revokeWhenClosed(tab js.Value, revoke func()) {
	var timer js.Value
	var check js.Func
	check = js.FuncOf(func(js.Value, []js.Value) any {
		if tab.Get("closed").Truthy() {
			js.Global().Call("clearInterval", timer)
			revoke()
			check.Release()
		}
		return nil
	})
	timer = js.Global().Call("setInterval", check, openTabCheckMillis)
}

// newBlob copies data into a browser Blob, or into a File when name is set.
func newBlob(name, mimeType string, data []byte) (js.Value, error) {
	u8Ctor, err := safeGetJS(nil, "Uint8Array")
	if err != nil {
		return js.Undefined(), err
	}
	u8, err := safeNewDeviceJS(u8Ctor, len(data))
	if err != nil {
		return js.Undefined(), err
	}
	js.CopyBytesToJS(u8, data)
	parts := []any{u8}
	opts := map[string]any{"type": mimeType}
	if name != "" {
		ctor, err := safeGetJS(nil, "File")
		if err != nil {
			return js.Undefined(), err
		}
		return safeNewDeviceJS(ctor, parts, name, opts)
	}
	ctor, err := safeGetJS(nil, "Blob")
	if err != nil {
		return js.Undefined(), err
	}
	return safeNewDeviceJS(ctor, parts, opts)
}
