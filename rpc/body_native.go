//go:build !js || !wasm

package rpc

import (
	"bytes"
	"io"
)

// maxResponsePrealloc caps single-buffer preallocation when no explicit
// maxBytes limit is supplied (for example when reading HTTP client responses).
const maxResponsePrealloc int64 = 64 << 20 // 64 MiB

// readBodyWithHint reads all bytes from r. When contentLength is known and
// within maxBytes (or maxResponsePrealloc when maxBytes <= 0), it allocates a
// single buffer of that size instead of growing via repeated copies.
func readBodyWithHint(r io.Reader, contentLength, maxBytes int64) ([]byte, error) {
	if contentLength == 0 {
		var probe [1]byte
		n, err := r.Read(probe[:])
		if err == io.EOF {
			if n == 0 {
				return nil, nil
			}
			return probe[:n], nil
		}
		if err != nil {
			if n > 0 {
				return probe[:n], err
			}
			return nil, err
		}
		var b bytes.Buffer
		b.Write(probe[:n])
		_, err = b.ReadFrom(r)
		return b.Bytes(), err
	}
	if contentLength > 0 && ((maxBytes > 0 && contentLength <= maxBytes) || (maxBytes <= 0 && contentLength <= maxResponsePrealloc)) {
		buf := make([]byte, contentLength)
		n, err := io.ReadFull(r, buf)
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return buf[:n], nil
		}
		if err != nil {
			return nil, err
		}
		// Probe one byte past contentLength so an underreported Content-Length
		// still surfaces trailing data and triggers http.MaxBytesError.
		var extra [1]byte
		en, eerr := r.Read(extra[:])
		if en == 0 && eerr == io.EOF {
			return buf, nil
		}
		if eerr != nil && en == 0 {
			return nil, eerr
		}
		var b bytes.Buffer
		b.Grow(len(buf) + en + 512)
		b.Write(buf)
		b.Write(extra[:en])
		if eerr == io.EOF {
			return b.Bytes(), nil
		}
		if eerr != nil {
			return nil, eerr
		}
		_, err = b.ReadFrom(r)
		return b.Bytes(), err
	}
	return io.ReadAll(r)
}
