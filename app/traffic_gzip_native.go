//go:build !js || !wasm

package app

import (
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
)

var gzipWriterPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

// NewGzipMiddleware returns an HTTP middleware that dynamically gzip-compresses
// responses at least minBytes long (default 512) when the client accepts gzip.
// It always sets Vary: Accept-Encoding, strips Content-Length when compressing,
// pools gzip.Writer instances, preserves http.Flusher, and skips HEAD, 204/304,
// already-encoded responses, and text/event-stream (SSE).
func NewGzipMiddleware(minBytes int) func(http.Handler) http.Handler {
	if minBytes <= 0 {
		minBytes = defaultGzipMinBytes
	}
	return func(next http.Handler) http.Handler {
		if next == nil {
			next = http.NotFoundHandler()
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			appendVaryHeader(w.Header(), "Accept-Encoding")
			if r.Method == http.MethodHead || !acceptsGzip(r.Header.Values("Accept-Encoding")) {
				next.ServeHTTP(w, r)
				return
			}

			gw := &gzipResponseWriter{
				w:        w,
				minBytes: minBytes,
				status:   http.StatusOK,
			}
			defer gw.close()
			next.ServeHTTP(gw, r)
		})
	}
}

func appendVaryHeader(h http.Header, token string) {
	for _, existing := range h.Values("Vary") {
		for _, part := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return
			}
		}
	}
	h.Add("Vary", token)
}

func acceptsGzip(values []string) bool {
	// RFC 9110 §12.5.3: evaluate all Accept-Encoding entries (last explicit
	// entry wins so a later gzip;q=0 overrides an earlier gzip;q=1), honor
	// wildcard *, and decline gzip when identity has a strictly higher q-value.
	qMap, wildcardQ, hasWildcard := parseAcceptEncodingValues(values)
	var gzipQ float64
	if q, ok := qMap["gzip"]; ok {
		gzipQ = q
	} else if hasWildcard {
		gzipQ = wildcardQ
	}
	if gzipQ <= 0 {
		return false
	}
	if idQ, ok := qMap["identity"]; ok && idQ > gzipQ {
		return false
	}
	return true
}

func isEventStreamContentType(contentType string) bool {
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return strings.EqualFold(strings.TrimSpace(strings.Split(contentType, ";")[0]), "text/event-stream")
	}
	return strings.EqualFold(mediaType, "text/event-stream")
}

func isUncompressibleStatus(code int) bool {
	return (code >= 100 && code < 200) || code == http.StatusNoContent || code == http.StatusNotModified
}

type gzipResponseWriter struct {
	w           http.ResponseWriter
	minBytes    int
	status      int
	wroteHeader bool
	decided     bool
	compressing bool
	buf         []byte
	gz          *gzip.Writer
}

func (gw *gzipResponseWriter) Header() http.Header {
	return gw.w.Header()
}

func (gw *gzipResponseWriter) WriteHeader(code int) {
	if isInformational(code) {
		gw.w.WriteHeader(code)
		return
	}
	if gw.wroteHeader {
		return
	}
	gw.wroteHeader = true
	gw.status = code

	if gw.shouldSkipCompression() {
		gw.decided = true
		gw.compressing = false
		gw.w.WriteHeader(code)
	}
}

func (gw *gzipResponseWriter) Write(p []byte) (int, error) {
	if !gw.wroteHeader {
		gw.WriteHeader(http.StatusOK)
	}
	if gw.decided {
		if gw.compressing {
			return gw.gz.Write(p)
		}
		return gw.w.Write(p)
	}
	if gw.shouldSkipCompression() {
		if err := gw.startRaw(); err != nil {
			return 0, err
		}
		return gw.w.Write(p)
	}
	if len(gw.buf)+len(p) < gw.minBytes {
		gw.buf = append(gw.buf, p...)
		return len(p), nil
	}

	if err := gw.startGzip(p); err != nil {
		return 0, err
	}
	if gw.compressing {
		return gw.gz.Write(p)
	}
	return gw.w.Write(p)
}

func (gw *gzipResponseWriter) Flush() {
	if !gw.decided {
		if !gw.wroteHeader {
			gw.wroteHeader = true
			gw.status = http.StatusOK
		}
		if len(gw.buf) >= gw.minBytes && !gw.shouldSkipCompression() {
			_ = gw.startGzip(nil)
		} else {
			_ = gw.startRaw()
		}
	}
	if gw.compressing && gw.gz != nil {
		_ = gw.gz.Flush()
	}
	if fl, ok := gw.w.(http.Flusher); ok {
		fl.Flush()
	}
}

func (gw *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return gw.w
}

func (gw *gzipResponseWriter) shouldSkipCompression() bool {
	if isUncompressibleStatus(gw.status) {
		return true
	}
	h := gw.w.Header()
	if hasNonEmptyHeaderValue(h, "Content-Encoding") {
		return true
	}
	if isEventStreamContentType(h.Get("Content-Type")) {
		return true
	}
	return false
}

func (gw *gzipResponseWriter) startRaw() error {
	gw.decided = true
	gw.compressing = false
	gw.w.WriteHeader(gw.status)
	if len(gw.buf) > 0 {
		buf := gw.buf
		gw.buf = nil
		_, err := gw.w.Write(buf)
		return err
	}
	return nil
}

func (gw *gzipResponseWriter) startGzip(nextChunk []byte) error {
	h := gw.w.Header()
	if h.Get("Content-Type") == "" {
		sample := sniffSample(gw.buf, nextChunk)
		if len(sample) > 0 {
			h.Set("Content-Type", http.DetectContentType(sample))
		}
	}
	if isEventStreamContentType(h.Get("Content-Type")) {
		return gw.startRaw()
	}

	gw.decided = true
	gw.compressing = true
	h.Del("Content-Length")
	// The gzip body has its own tag, so a cache that holds the identity copy
	// never mistakes it for the same representation.
	if etag := h.Get("ETag"); etag != "" && h.Get("Content-Encoding") == "" {
		h.Set("ETag", withCodingTag(etag, "gzip"))
	}
	h.Set("Content-Encoding", "gzip")
	appendVaryHeader(h, "Accept-Encoding")
	gw.w.WriteHeader(gw.status)

	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(gw.w)
	gw.gz = gz

	if len(gw.buf) > 0 {
		buf := gw.buf
		gw.buf = nil
		if _, err := gw.gz.Write(buf); err != nil {
			return err
		}
	}
	return nil
}

func sniffSample(a, b []byte) []byte {
	const maxSniff = 512
	if len(a) >= maxSniff {
		return a[:maxSniff]
	}
	if len(a) == 0 {
		if len(b) > maxSniff {
			return b[:maxSniff]
		}
		return b
	}
	need := maxSniff - len(a)
	if need > len(b) {
		need = len(b)
	}
	sample := make([]byte, len(a)+need)
	copy(sample, a)
	copy(sample[len(a):], b[:need])
	return sample
}

func (gw *gzipResponseWriter) close() {
	if gw.compressing && gw.gz != nil {
		_ = gw.gz.Close()
		gw.gz.Reset(io.Discard)
		gzipWriterPool.Put(gw.gz)
		gw.gz = nil
		return
	}
	if !gw.decided {
		if len(gw.buf) > 0 {
			_ = gw.startRaw()
		} else if gw.wroteHeader {
			gw.decided = true
			gw.w.WriteHeader(gw.status)
		}
	}
}
