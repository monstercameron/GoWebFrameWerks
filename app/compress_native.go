//go:build !js || !wasm

package app

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
)

// compressionSettings is what Handler reads from WithCompression and
// WithoutCompression. The zero value is never used: Handler starts from
// compressionDefaults, so compression is on at gzip.DefaultCompression.
type compressionSettings struct {
	off   bool
	level int
}

// WithCompression gzip-compresses text responses at the given level: a
// gzip.HuffmanOnly (-2) to gzip.BestCompression (9) value, or
// gzip.DefaultCompression (-1). Any other value selects the default level.
//
// Handler applies it to server-rendered documents (streamed and buffered), to
// the text public files it serves, and to other text responses outside the
// /_fw/ prefix. Compression is on by default; this option only changes the
// level. The response is compressed only when the client sends
// Accept-Encoding with gzip (a q-value above zero), and only when all of these
// hold:
//
//   - the status is not 1xx, 204, 205, 206 or 304, and the request is not HEAD
//     or a Range request;
//   - the response does not already carry a Content-Encoding;
//   - the Content-Type is text/*, JSON, XML, JavaScript or SVG, and it is not
//     text/event-stream;
//   - the response has no Cache-Control: no-transform and no Set-Cookie header;
//   - a buffered body reaches 512 bytes. A response that is flushed (a streamed
//     Suspense chunk) starts compressing at the first flush, whatever its size.
//
// A compressed response has no Content-Length, its ETag gets a gzip suffix so
// it never matches the identity representation, and it carries
// Vary: Accept-Encoding. Every response Handler writes outside /_fw/ carries
// Vary: Accept-Encoding, compressed or not.
//
// BREACH: compression lets an attacker who can make the victim's browser send
// requests with the victim's cookies learn secrets in the body by watching
// the compressed length, when the same body also reflects attacker-chosen
// input (a query value echoed into the page, for example). The framework
// never compresses a response that sets a cookie, which covers session and
// CSRF-cookie responses. A page that reflects request input next to a secret
// that is not in a cookie (a token rendered into the body) should be served
// with WithoutCompression.
func WithCompression(level int) HandlerOption {
	lvl := normalizeGzipLevel(level)
	return handlerOptFn(func(cfg *handlerConfig) {
		cfg.compression = compressionSettings{level: lvl}
	})
}

// WithoutCompression turns off the compression that Handler applies by default:
// documents, text public files and encoded public-file siblings (.br, .gz,
// .zst) are sent as they are. Use it when a CDN or reverse proxy compresses
// responses already, or for pages that reflect request input next to secrets
// that are not in cookies (see WithCompression on BREACH).
func WithoutCompression() HandlerOption {
	return handlerOptFn(func(cfg *handlerConfig) {
		cfg.compression.off = true
	})
}

// compressionDefaults is the compressionSettings a Handler starts from.
var compressionDefaults = compressionSettings{level: gzip.DefaultCompression}

// normalizeGzipLevel maps a level outside gzip's range to DefaultCompression.
func normalizeGzipLevel(level int) int {
	if level < gzip.HuffmanOnly || level > gzip.BestCompression {
		return gzip.DefaultCompression
	}
	return level
}

// gzipLevelPools holds reusable gzip writers per level, indexed by level minus
// gzip.HuffmanOnly. A writer is reset to io.Discard before it returns to its
// pool, so an idle pool never retains a client connection.
var gzipLevelPools [gzip.BestCompression - gzip.HuffmanOnly + 1]sync.Pool

func getGzipWriter(level int) *gzip.Writer {
	if gz, ok := gzipLevelPools[level-gzip.HuffmanOnly].Get().(*gzip.Writer); ok {
		return gz
	}
	gz, err := gzip.NewWriterLevel(io.Discard, level)
	if err != nil {
		// Unreachable: normalizeGzipLevel keeps level inside gzip's range.
		return gzip.NewWriter(io.Discard)
	}
	return gz
}

func putGzipWriter(level int, gz *gzip.Writer) {
	gz.Reset(io.Discard)
	gzipLevelPools[level-gzip.HuffmanOnly].Put(gz)
}

// compressResponses wraps next so that text responses outside /_fw/ are
// compressed. It is the outermost layer of Handler, outside the SSR route cache,
// so the cache stores identity bytes and headers and can rotate CSP nonces; a
// cache hit is compressed here like any other response.
func compressResponses(level int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/_fw/") {
				next.ServeHTTP(w, r)
				return
			}
			if sink, ok := w.(compressionSink); ok {
				// A route cache sits outside this handler. It stores identity
				// bytes and headers, and compresses what it sends, so the
				// handler must not add a second encoding layer here.
				sink.attachCompression(r, level)
				next.ServeHTTP(w, r)
				return
			}
			cw := newCompressWriter(w, r, level)
			defer cw.close()
			next.ServeHTTP(cw, r)
		})
	}
}

// encodingPolicy records the compression a response was captured with, so a
// cached copy is compressed the same way when it is served again.
type encodingPolicy struct {
	on    bool
	level int
}

// compressionSink is a response writer that keeps the identity representation
// of a response (the route cache) and compresses on its own behalf. The handler
// does not wrap such a writer; it calls attachCompression instead.
type compressionSink interface {
	attachCompression(r *http.Request, level int)
}

// writeCachedResponse sends a stored response. An entry captured with
// compression on is compressed here, under the same policy as a fresh response,
// so a hit and a miss agree; an identity entry is sent as stored.
func writeCachedResponse(w http.ResponseWriter, r *http.Request, entry *routeCacheEntry, hdr http.Header, body []byte, cacheStatus string) {
	if !entry.policy.on {
		writeRouteCacheResponse(w, r.Method == http.MethodHead, hdr, body, cacheStatus)
		return
	}
	cw := newCompressWriter(w, r, entry.policy.level)
	defer cw.close()
	writeRouteCacheResponse(cw, r.Method == http.MethodHead, hdr, body, cacheStatus)
}

// Writer states. A writer starts pending: it holds the status and the first
// bytes until it knows whether the body is compressed.
const (
	compressPending = iota
	compressIdentity
	compressGzip
)

// compressWriter decides, on the first body bytes, flush or close, whether a
// response is gzip-compressed. Headers are not sent before that decision, so
// Content-Type, Content-Encoding and Content-Length are settled first.
type compressWriter struct {
	w           http.ResponseWriter
	level       int
	state       int
	status      int
	wroteHeader bool
	buf         []byte
	gz          *gzip.Writer
}

// newCompressWriter sets Vary on the response and returns a writer that
// compresses only when r allows it. HEAD and Range requests are sent as
// identity: a HEAD response has no body to compress, and a Range applies to
// the identity representation.
func newCompressWriter(w http.ResponseWriter, r *http.Request, level int) *compressWriter {
	appendVaryHeader(w.Header(), "Accept-Encoding")
	cw := &compressWriter{w: w, level: level, status: http.StatusOK}
	if r.Method == http.MethodHead || r.Header.Get("Range") != "" || !acceptsGzip(r.Header.Values("Accept-Encoding")) {
		cw.state = compressIdentity
	}
	return cw
}

func (cw *compressWriter) Header() http.Header {
	return cw.w.Header()
}

func (cw *compressWriter) WriteHeader(code int) {
	if isInformational(code) {
		cw.w.WriteHeader(code)
		return
	}
	if cw.wroteHeader {
		return
	}
	cw.wroteHeader = true
	cw.status = code
	if cw.state == compressIdentity || !compressibleStatus(code) {
		cw.state = compressIdentity
		cw.w.WriteHeader(code)
	}
}

func (cw *compressWriter) Write(p []byte) (int, error) {
	if !cw.wroteHeader {
		cw.WriteHeader(http.StatusOK)
	}
	switch cw.state {
	case compressIdentity:
		return cw.w.Write(p)
	case compressGzip:
		return cw.gz.Write(p)
	}
	cw.buf = append(cw.buf, p...)
	if len(cw.buf) < defaultGzipMinBytes {
		return len(p), nil
	}
	if err := cw.decide(); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Flush starts compression for a pending response whatever its size, because a
// flush means the body is streamed and the client waits for it. The Flush error
// is not returned: the next Write reports a broken connection.
func (cw *compressWriter) Flush() {
	if !cw.wroteHeader {
		cw.WriteHeader(http.StatusOK)
	}
	if cw.state == compressPending {
		_ = cw.decide()
	}
	if cw.state == compressGzip {
		_ = cw.gz.Flush()
	}
	_ = http.NewResponseController(cw.w).Flush()
}

// Unwrap lets http.ResponseController reach the connection's writer (deadlines,
// hijacking, full-duplex) through this writer.
func (cw *compressWriter) Unwrap() http.ResponseWriter {
	return cw.w
}

// decide picks the representation for a pending response and sends the held
// bytes. Compression needs a compressible Content-Type, no Content-Encoding,
// no Set-Cookie and no no-transform; otherwise the response goes out as identity.
func (cw *compressWriter) decide() error {
	h := cw.w.Header()
	if h.Get("Content-Type") == "" && len(cw.buf) > 0 {
		h.Set("Content-Type", http.DetectContentType(sniffSample(cw.buf, nil)))
	}
	if !worthCompressing(h) {
		return cw.sendIdentity()
	}
	cw.state = compressGzip
	h.Del("Content-Length")
	// The gzip representation gets its own tag, so a cache that holds the
	// identity copy never mixes the two. A weak tag is shared by both.
	if etag := h.Get("ETag"); etag != "" {
		h.Set("ETag", withCodingTag(etag, "gzip"))
	}
	h.Set("Content-Encoding", "gzip")
	cw.w.WriteHeader(cw.status)
	cw.gz = getGzipWriter(cw.level)
	cw.gz.Reset(cw.w)
	buf := cw.buf
	cw.buf = nil
	if len(buf) == 0 {
		return nil
	}
	_, err := cw.gz.Write(buf)
	return err
}

// sendIdentity sends a pending response uncompressed.
func (cw *compressWriter) sendIdentity() error {
	cw.state = compressIdentity
	cw.w.WriteHeader(cw.status)
	buf := cw.buf
	cw.buf = nil
	if len(buf) == 0 {
		return nil
	}
	_, err := cw.w.Write(buf)
	return err
}

// close finishes the response. A gzip stream is closed and its writer goes back
// to the pool. A pending response that never reached the size threshold is sent
// as identity. Errors from these final writes belong to a client that has gone,
// which the server already handles, so they are not returned.
func (cw *compressWriter) close() {
	switch cw.state {
	case compressGzip:
		_ = cw.gz.Close()
		putGzipWriter(cw.level, cw.gz)
		cw.gz = nil
	case compressPending:
		if cw.wroteHeader {
			_ = cw.sendIdentity()
		}
	}
}

// compressibleStatus reports whether a response with this status can carry a
// body that is compressed. 1xx, 204, 205, 206 and 304 cannot be compressed.
func compressibleStatus(code int) bool {
	return code >= http.StatusOK && code != http.StatusNoContent && code != http.StatusResetContent &&
		code != http.StatusPartialContent && code != http.StatusNotModified
}

// worthCompressing reports whether the headers allow the body to be compressed.
func worthCompressing(h http.Header) bool {
	if hasNonEmptyHeaderValue(h, "Content-Encoding") || len(h.Values("Set-Cookie")) > 0 {
		return false
	}
	ct := h.Get("Content-Type")
	if isEventStreamContentType(ct) || !isCompressibleContentType(ct) {
		return false
	}
	return !hasCacheDirective(h, "no-transform")
}

// hasCacheDirective reports whether any Cache-Control header lists directive.
func hasCacheDirective(h http.Header, directive string) bool {
	for _, cc := range h.Values("Cache-Control") {
		for _, d := range strings.Split(cc, ",") {
			if strings.EqualFold(strings.TrimSpace(d), directive) {
				return true
			}
		}
	}
	return false
}

// isCompressibleContentType reports whether a Content-Type names a text format.
// Images (other than SVG), fonts, media and wasm are already compressed or
// binary, so they are left alone.
func isCompressibleContentType(ct string) bool {
	mt, _, _ := strings.Cut(ct, ";")
	mt = strings.ToLower(strings.TrimSpace(mt))
	switch mt {
	case "application/javascript", "application/json", "application/xml",
		"application/xhtml+xml", "image/svg+xml", "application/manifest+json":
		return true
	}
	return strings.HasPrefix(mt, "text/") || strings.HasSuffix(mt, "+json") || strings.HasSuffix(mt, "+xml")
}
