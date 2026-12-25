package rpc

import (
	"context"
	"io"
)

// MultipartFile describes a file part for Upload. On js/wasm, Blob or a Body
// implementing JSBlob() (any, bool) enables zero-copy FormData uploads.
type MultipartFile struct {
	Field       string
	Filename    string
	ContentType string
	Size        int64
	Body        io.Reader
	Blob        any
}

// JSBlob returns an underlying JS Blob/File value if present, enabling
// zero-copy FormData uploads on js/wasm without importing web/device.
func (f MultipartFile) JSBlob() (any, bool) {
	if f.Blob != nil {
		return f.Blob, true
	}
	if f.Body != nil {
		if provider, ok := f.Body.(interface{ JSBlob() (any, bool) }); ok {
			return provider.JSBlob()
		}
	}
	return nil, false
}

// Upload sends a multipart/form-data request to path and decodes the JSON
// response into Out.
func Upload[Out any](ctx context.Context, path string, fields map[string]string, files []MultipartFile, onProgress func(sent, total int64)) (Out, error) {
	var zero Out
	if ctx == nil {
		ctx = context.Background()
	}
	var out Out
	if err := uploadTransport(ctx, path, path, fields, files, onProgress, &out); err != nil {
		return zero, err
	}
	return out, nil
}
