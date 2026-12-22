//go:build !js || !wasm

package app

import (
	"bytes"
	"net/http"
)

type routeCacheCaptureWriter struct {
	w            http.ResponseWriter
	status       int
	wroteHeader  bool
	maxBodyBytes int
	buf          bytes.Buffer
	overflow     bool
	// header is the response header as the handler sent it, copied before the
	// first byte goes out. Compression outside the cache sets Content-Encoding
	// when it sends its first bytes, so reading w.Header() after the handler
	// returns would store a coded header with the identity body.
	header http.Header
	// policy and comp are set by attachCompression: the cache compresses what it
	// sends to the client, and the capture keeps the identity bytes it stores.
	policy encodingPolicy
	comp   *compressWriter
}

func (cw *routeCacheCaptureWriter) Header() http.Header {
	return cw.w.Header()
}

// attachCompression puts a compressWriter between the capture and the client,
// so the handler's identity output is compressed on its way out and stored
// uncompressed. It is a no-op once attached or after the first write.
func (cw *routeCacheCaptureWriter) attachCompression(r *http.Request, level int) {
	if cw.policy.on || cw.wroteHeader {
		return
	}
	cw.policy = encodingPolicy{on: true, level: level}
	cw.comp = newCompressWriter(cw.w, r, level)
	cw.w = cw.comp
}

// finish closes the compressed stream, if any, after the handler returns.
func (cw *routeCacheCaptureWriter) finish() {
	if cw.comp != nil {
		cw.comp.close()
	}
}

// headers returns the header snapshot, or the live header when nothing was
// written.
func (cw *routeCacheCaptureWriter) headers() http.Header {
	if cw.header != nil {
		return cw.header
	}
	return cw.w.Header()
}

func (cw *routeCacheCaptureWriter) snapshot() {
	if cw.header == nil {
		cw.header = cw.w.Header().Clone()
	}
}

func (cw *routeCacheCaptureWriter) WriteHeader(code int) {
	if isInformational(code) {
		cw.w.WriteHeader(code)
		return
	}
	if cw.wroteHeader {
		return
	}
	cw.snapshot()
	cw.wroteHeader = true
	cw.status = code
	cw.w.WriteHeader(code)
}

func (cw *routeCacheCaptureWriter) Write(p []byte) (int, error) {
	if !cw.wroteHeader {
		cw.WriteHeader(http.StatusOK)
	}
	if !cw.overflow && cw.status == http.StatusOK {
		if cw.buf.Len()+len(p) > cw.maxBodyBytes {
			cw.overflow = true
			cw.buf.Reset()
		} else {
			_, _ = cw.buf.Write(p)
		}
	}
	return cw.w.Write(p)
}

func (cw *routeCacheCaptureWriter) Flush() {
	cw.snapshot()
	if fl, ok := cw.w.(http.Flusher); ok {
		fl.Flush()
	}
}

func (cw *routeCacheCaptureWriter) Unwrap() http.ResponseWriter {
	return cw.w
}

func (cw *routeCacheCaptureWriter) bytes() []byte {
	if cw.buf.Len() == 0 {
		return nil
	}
	out := make([]byte, cw.buf.Len())
	copy(out, cw.buf.Bytes())
	return out
}

type routeCacheBackgroundWriter struct {
	header       http.Header
	status       int
	wroteHeader  bool
	maxBodyBytes int
	buf          bytes.Buffer
	overflow     bool
	// policy records the compression a stale refresh would have used. The
	// refresh stores identity bytes; hits compress them with this policy.
	policy encodingPolicy
}

func (bw *routeCacheBackgroundWriter) attachCompression(_ *http.Request, level int) {
	bw.policy = encodingPolicy{on: true, level: level}
}

func (bw *routeCacheBackgroundWriter) Header() http.Header {
	return bw.header
}

func (bw *routeCacheBackgroundWriter) WriteHeader(code int) {
	if isInformational(code) {
		return
	}
	if bw.wroteHeader {
		return
	}
	bw.wroteHeader = true
	bw.status = code
}

func (bw *routeCacheBackgroundWriter) Write(p []byte) (int, error) {
	if !bw.wroteHeader {
		bw.WriteHeader(http.StatusOK)
	}
	if !bw.overflow && bw.status == http.StatusOK {
		if bw.buf.Len()+len(p) > bw.maxBodyBytes {
			bw.overflow = true
			bw.buf.Reset()
		} else {
			_, _ = bw.buf.Write(p)
		}
	}
	return len(p), nil
}

func (bw *routeCacheBackgroundWriter) Flush() {}

func (bw *routeCacheBackgroundWriter) bytes() []byte {
	if bw.buf.Len() == 0 {
		return nil
	}
	out := make([]byte, bw.buf.Len())
	copy(out, bw.buf.Bytes())
	return out
}
