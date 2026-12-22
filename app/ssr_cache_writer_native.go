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
}

func (cw *routeCacheCaptureWriter) Header() http.Header {
	return cw.w.Header()
}

func (cw *routeCacheCaptureWriter) WriteHeader(code int) {
	if isInformational(code) {
		cw.w.WriteHeader(code)
		return
	}
	if cw.wroteHeader {
		return
	}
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
