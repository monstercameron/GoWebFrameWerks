//go:build !js || !wasm

package device

import (
	"bytes"
	"context"
	"io"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

type filePlatform struct{}

func (filePlatform) hasJS() bool { return false }

func (filePlatform) readBytes(_ context.Context) ([]byte, error) {
	return nil, ErrUnavailable
}

func (filePlatform) reader(f File) io.Reader {
	return bytes.NewReader(f.data)
}

func (filePlatform) jsBlob() (any, bool) {
	return nil, false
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
	case *[]File:
		if v == nil || len(*v) == 0 {
			return nil
		}
		out := make([]File, len(*v))
		copy(out, *v)
		return out
	case File:
		return []File{v}
	default:
		return nil
	}
}

// filesFromDropEvent builds File values from ev.Files, which on native builds
// reads the fixture a test harness attached; a native event otherwise carries
// no browser DataTransfer.
func filesFromDropEvent(ev h.Event) []File {
	list := ev.Files()
	if len(list) == 0 {
		return nil
	}
	out := make([]File, len(list))
	for i, ef := range list {
		// Memory-backed event files never fail to read.
		data, _ := ef.Bytes(context.Background())
		out[i] = File{Name: ef.Name, Type: ef.Type, Size: ef.Size, LastModified: ef.LastModified, data: data}
	}
	return out
}

// DownloadBlob triggers a Strict-CSP-safe browser file download (or records a sanitized
// DownloadedBlob on the Mock in ctx on native builds).
func DownloadBlob(ctx context.Context, filename, mimeType string, data []byte) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	m, ok := mockFromContext(ctx)
	if !ok {
		return ErrUnavailable
	}
	safeName := sanitizeDownloadFilename(filename)
	mime := normalizeDownloadMimeType(mimeType)
	var copied []byte
	if len(data) > 0 {
		copied = make([]byte, len(data))
		copy(copied, data)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.DownloadErr != nil {
		return m.DownloadErr
	}
	m.Downloads = append(m.Downloads, DownloadedBlob{
		Filename: safeName,
		MimeType: mime,
		Data:     copied,
	})
	return nil
}
