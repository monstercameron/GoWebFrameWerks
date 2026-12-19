//go:build !js || !wasm

package device

import (
	"context"
)

// ClipboardWriteText writes text to the system clipboard (or the Mock in ctx).
func ClipboardWriteText(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ClipboardErr != nil {
		return m.ClipboardErr
	}
	m.ClipboardText = text
	return nil
}

// ClipboardReadText reads text from the system clipboard (or the Mock in ctx).
func ClipboardReadText(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return "", ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.ClipboardErr != nil {
		return "", m.ClipboardErr
	}
	return m.ClipboardText, nil
}

// ReadClipboardImage reads image bytes and MIME type from the clipboard (or the Mock in ctx).
func ReadClipboardImage(ctx context.Context) (data []byte, mimeType string, err error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return nil, "", ErrUnavailable
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.ClipboardErr != nil {
		return nil, "", m.ClipboardErr
	}
	if len(m.ClipboardImage) == 0 && m.ClipboardImageMIME == "" {
		return nil, "", ErrUnavailable
	}
	var copied []byte
	if len(m.ClipboardImage) > 0 {
		copied = make([]byte, len(m.ClipboardImage))
		copy(copied, m.ClipboardImage)
	} else {
		copied = []byte{}
	}
	return copied, normalizeClipboardImageMIME(m.ClipboardImageMIME), nil
}

// WriteClipboardImage writes an image blob with the given MIME type to the clipboard (or the Mock in ctx).
func WriteClipboardImage(ctx context.Context, mimeType string, data []byte) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	var copied []byte
	if len(data) > 0 {
		copied = make([]byte, len(data))
		copy(copied, data)
	} else {
		copied = []byte{}
	}
	mime := normalizeClipboardImageMIME(mimeType)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ClipboardErr != nil {
		return m.ClipboardErr
	}
	m.ClipboardImage = copied
	m.ClipboardImageMIME = mime
	return nil
}
