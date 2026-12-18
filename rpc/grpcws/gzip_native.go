//go:build !js || !wasm

package grpcws

import (
	"bytes"
	"compress/gzip"
	"io"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func gzipCompress(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if len(data) > 0 {
		if _, err := zw.Write(data); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gzipDecompress(data []byte, maxBytes int) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid gzip payload", err)
	}
	defer func() { _ = zr.Close() }()

	if maxBytes <= 0 {
		maxBytes = DefaultMaxMessageBytes
	}
	out, err := io.ReadAll(io.LimitReader(zr, int64(maxBytes)+1))
	if err != nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: corrupt gzip stream", err)
	}
	if len(out) > maxBytes {
		return nil, errcode.New(errcode.RPCTooLarge, "grpcws: decompressed LPM exceeds max message bytes", nil)
	}
	return out, nil
}
