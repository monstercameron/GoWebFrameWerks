//go:build !js || !wasm

package device

import (
	"bytes"
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// PreviewBytes makes a preview of a picture the app holds as bytes, for
// h.ImagePreview or h.SrcPreview. The rx.Owner in ctx owns the URL and revokes
// it when it is disposed.
//
// mimeType must be exactly image/png, image/jpeg, image/gif, image/webp or
// image/avif, and data must start like that type. For anything else, and
// without an owner in ctx, the result is the zero value: check it with IsZero.
// A development build (-tags fwdev) also logs why. The page's
// Content-Security-Policy must allow blob: pictures; see app.WithImagePreviews.
//
// On native builds the result is always the zero value.
func PreviewBytes(_ context.Context, _ string, _ []byte) h.PreviewURL {
	return h.PreviewURL{}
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
//
// Native builds check the type in the same way, then record the call in
// Mock.OpenedBlobs, or return ErrUnavailable when ctx has no Mock. Set
// Mock.OpenErr to test a failure such as ErrBlocked.
func OpenBlob(ctx context.Context, name, mimeType string, data []byte) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if !showable(mimeType, data, true) {
		return ErrUnsupportedType
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.OpenErr != nil {
		return m.OpenErr
	}
	m.OpenedBlobs = append(m.OpenedBlobs, OpenedBlob{
		Name:     sanitizeDownloadFilename(name),
		MimeType: mimeType,
		Data:     bytes.Clone(data),
	})
	return nil
}
