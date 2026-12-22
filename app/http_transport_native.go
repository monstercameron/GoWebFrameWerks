//go:build !js || !wasm

package app

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// DefaultMaxDecompressedBytes is the default cap (4 MiB) for decompressed
// incoming request payloads in PayloadMiddleware.
const DefaultMaxDecompressedBytes int64 = 4 << 20

// DefaultMaxCompressedBytes is the default cap (2 MiB) for compressed
// incoming request payloads in PayloadMiddleware.
const DefaultMaxCompressedBytes int64 = 2 << 20

const maxContentEncodingLayers = 4

// HTTP2Options configures native HTTP/2 (h2 and h2c) support on *http.Server.
type HTTP2Options struct {
	EnableH2C            bool
	MaxConcurrentStreams uint32
	MaxReadFrameSize     uint32
	IdleTimeout          time.Duration
}

// WithHTTP2 configures srv.Protocols (HTTP/1.1, HTTP/2, and optional h2c) and
// srv.HTTP2 using Go's standard library http.Protocols and http.HTTP2Config.
func WithHTTP2(opts ...HTTP2Options) ServerOption {
	var o HTTP2Options
	if len(opts) > 0 {
		o = opts[0]
	}
	return serverOptFn(func(c *serverConfig) {
		cp := o
		c.http2Opts = &cp
	})
}

func applyHTTP2ServerConfig(srv *http.Server, opts *HTTP2Options) {
	if srv == nil || opts == nil {
		return
	}
	var p http.Protocols
	p.SetHTTP1(true)
	p.SetHTTP2(true)
	p.SetUnencryptedHTTP2(opts.EnableH2C)
	srv.Protocols = &p

	h2Cfg := &http.HTTP2Config{}
	if opts.MaxConcurrentStreams > 0 {
		h2Cfg.MaxConcurrentStreams = int(opts.MaxConcurrentStreams)
	}
	if opts.MaxReadFrameSize > 0 {
		h2Cfg.MaxReadFrameSize = int(opts.MaxReadFrameSize)
	}
	srv.HTTP2 = h2Cfg

	if opts.IdleTimeout > 0 {
		srv.IdleTimeout = opts.IdleTimeout
	}
}

// HTTP3Listener is a pluggable QUIC/HTTP/3 transport listener interface.
// External QUIC implementations can satisfy this interface without adding
// third-party dependencies to the root module. The optional companion
// interfaces HTTP3Shutdowner and HTTP3Liveness add graceful drain and
// liveness reporting without changing this interface.
type HTTP3Listener interface {
	ListenAndServeHTTP3(ctx context.Context, addr string, handler http.Handler) error
}

// HTTP3Shutdowner is an optional interface an HTTP3Listener implements to
// drain. ShutdownHTTP3 calls it after readiness is withdrawn.
type HTTP3Shutdowner interface {
	Shutdown(ctx context.Context) error
}

// HTTP3Liveness is an optional interface an HTTP3Listener implements to report
// whether its QUIC socket is serving. Up returns false while the listener is
// binding, retrying, or stopped. WithHTTP3AltSvc follows it and sends
// "Alt-Svc: clear" while HTTP/3 is down, so browsers stop trying a dead port.
type HTTP3Liveness interface {
	Up() bool
}

// ShutdownHTTP3 gracefully drains l when it implements HTTP3Shutdowner and
// returns nil for listeners that do not. Call it after readiness is withdrawn
// and before the final cancel of the context given to ListenAndServeHTTP3.
func ShutdownHTTP3(ctx context.Context, l HTTP3Listener) error {
	s, ok := l.(HTTP3Shutdowner)
	if !ok {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return s.Shutdown(ctx)
}

// HTTP3RetryPolicy makes ListenAndServeHTTP3 supervise its listener: a failed
// bind or serve error is reported to OnError and retried with exponential
// backoff instead of being returned. The zero value of each field selects the
// default noted on it.
type HTTP3RetryPolicy struct {
	// Initial is the first delay before a retry. Zero means 500ms.
	Initial time.Duration
	// Max caps the delay between attempts. Zero means 30s.
	Max time.Duration
	// MaxAttempts is the number of failed attempts before giving up and
	// returning the last error. Zero retries until the context is done.
	MaxAttempts int
	// OnError, when set, observes every failed attempt (1-based).
	OnError func(attempt int, err error)
}

// HTTP3Options configures HTTP/3 advertisement, WebTransport signaling, a
// pluggable HTTP3Listener, and an optional supervision policy.
type HTTP3Options struct {
	AltSvcPort         int
	AltSvcMaxAge       time.Duration
	EnableWebTransport bool
	Listener           HTTP3Listener
	// Retry, when non-nil, retries failed attempts under the given policy.
	// When nil, the first error from the listener is returned.
	Retry *HTTP3RetryPolicy
}

// ListenAndServeHTTP3 starts an HTTP/3 server using opts.Listener, optionally
// wrapping handler with Alt-Svc and RFC 9218 Priority headers when AltSvcPort > 0.
// When the listener implements HTTP3Liveness, the Alt-Svc header follows it.
//
// With opts.Retry set, failed attempts are retried until ctx is done, so a
// UDP port that is busy at boot does not take the process down. A context
// cancellation returns nil. Drain the listener with ShutdownHTTP3.
//
// Note: a single UDP socket cannot use SO_REUSEPORT handover the way a TCP
// listener can, so a restart briefly drops HTTP/3 and clients fall back to
// HTTP/2 until the new process binds the port again.
func ListenAndServeHTTP3(ctx context.Context, addr string, handler http.Handler, opts HTTP3Options) error {
	if opts.Listener == nil {
		return errcode.New(errcode.RPCBadRequest, "http3 listener must not be nil", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.AltSvcPort > 0 {
		handler = http3AltSvc(opts.AltSvcPort, opts.AltSvcMaxAge, listenerLiveness(opts.Listener), false)(handler)
	}
	if opts.Retry == nil {
		return opts.Listener.ListenAndServeHTTP3(ctx, addr, handler)
	}
	return serveHTTP3WithRetry(ctx, addr, handler, opts.Listener, *opts.Retry)
}

func serveHTTP3WithRetry(ctx context.Context, addr string, handler http.Handler, l HTTP3Listener, p HTTP3RetryPolicy) error {
	if p.Initial <= 0 {
		p.Initial = 500 * time.Millisecond
	}
	if p.Max <= 0 {
		p.Max = 30 * time.Second
	}
	delay := min(p.Initial, p.Max)
	for attempt := 1; ; attempt++ {
		err := l.ListenAndServeHTTP3(ctx, addr, handler)
		if err == nil || ctx.Err() != nil {
			return nil
		}
		if p.OnError != nil {
			p.OnError(attempt, err)
		}
		if p.MaxAttempts > 0 && attempt >= p.MaxAttempts {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		delay = min(delay*2, p.Max)
	}
}

func listenerLiveness(l HTTP3Listener) func() bool {
	if lv, ok := l.(HTTP3Liveness); ok {
		return lv.Up
	}
	return nil
}

// WithHTTP3Liveness makes WithHTTP3AltSvc follow the liveness of l. Pass the
// same listener that serves HTTP/3 through ListenAndServeHTTP3. Listeners that
// do not implement HTTP3Liveness are treated as always up.
func WithHTTP3Liveness(l HTTP3Listener) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		if lv, ok := l.(HTTP3Liveness); ok {
			c.h3Liveness = lv
		}
	})
}

// WithHTTP3AltSvc emits standards-compliant Alt-Svc headers advertising HTTP/3
// and sets RFC 9218 Priority hints: u=1 for .wasm, and u=0, i for documents
// (Accept text/html or Sec-Fetch-Dest: document) and event streams. Other
// responses, such as fonts and images, get no Priority header.
// When WithHTTP3Liveness names the listener, the header is "Alt-Svc: clear"
// while that listener is down.
// This middleware only covers responses that reach the handler. Use AltSvc
// outermost to cover public files and probes served ahead of it.
func WithHTTP3AltSvc(port int, maxAge time.Duration) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.middlewares = append(c.middlewares, func(next http.Handler) http.Handler {
			var live func() bool
			if c.h3Liveness != nil {
				live = c.h3Liveness.Up
			}
			return http3AltSvc(port, maxAge, live, true)(next)
		})
	})
}

// AltSvc returns middleware that sets an Alt-Svc header advertising HTTP/3 on
// every response it wraps. Install it outermost, around the mux and any public
// file or health handler, so those responses carry the advertisement too.
func AltSvc(port int, maxAge time.Duration) func(http.Handler) http.Handler {
	return http3AltSvc(port, maxAge, nil, false)
}

func altSvcHeaderValue(port int, maxAge time.Duration) string {
	if port <= 0 {
		port = 443
	}
	if maxAge <= 0 {
		maxAge = 24 * time.Hour
	}
	sec := int64(maxAge.Seconds())
	if sec < 1 {
		sec = 1
	}
	return `h3=":` + strconv.Itoa(port) + `"; ma=` + strconv.FormatInt(sec, 10)
}

// http3AltSvc advertises HTTP/3 on every response. A nil live means always up.
// While live reports false it sends "Alt-Svc: clear" so clients forget the port.
func http3AltSvc(port int, maxAge time.Duration, live func() bool, priority bool) func(http.Handler) http.Handler {
	altSvc := altSvcHeaderValue(port, maxAge)
	return func(next http.Handler) http.Handler {
		if next == nil {
			return nil
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			if live == nil || live() {
				h.Set("Alt-Svc", altSvc)
			} else {
				h.Set("Alt-Svc", "clear")
			}
			if priority {
				applyPriorityHint(h, r)
			}
			next.ServeHTTP(wrapProtoWriter(w, r), r)
		})
	}
}

// applyPriorityHint sets RFC 9218 urgency. Wasm gets u=1. Documents and event
// streams get u=0, i. Everything else, such as fonts and images, is left unset
// so it does not outrank the loader and Wasm.
func applyPriorityHint(h http.Header, r *http.Request) {
	if r == nil || r.URL == nil {
		return
	}
	if strings.HasSuffix(strings.ToLower(r.URL.Path), ".wasm") {
		h.Set("Priority", "u=1")
		return
	}
	accept := r.Header.Values("Accept")
	if headersContainSubstringFold(accept, "text/event-stream") ||
		headersContainSubstringFold(accept, "text/html") ||
		strings.EqualFold(r.Header.Get("Sec-Fetch-Dest"), "document") {
		h.Set("Priority", "u=0, i")
	}
}

// WriteEarlyHints emits a 103 Early Hints informational response with Link
// preload headers over HTTP/2 and HTTP/3 while safely skipping on HTTP/1.0
// and HTTP/1.1 connections where 103 Early Hints is unsupported.
func WriteEarlyHints(w http.ResponseWriter, preloadLinks ...string) {
	if w == nil || len(preloadLinks) == 0 {
		return
	}
	if pm, ok := w.(interface{ ProtoMajor() int }); ok && pm.ProtoMajor() < 2 {
		return
	}
	added := false
	for _, link := range preloadLinks {
		link = strings.TrimSpace(link)
		if link == "" {
			continue
		}
		w.Header().Add("Link", link)
		added = true
	}
	if added {
		w.WriteHeader(http.StatusEarlyHints)
	}
}

// PayloadConfig configures safe HTTP/2 and HTTP/3 request/response payload handling.
type PayloadConfig struct {
	MaxDecompressedBytes int64
	MaxCompressedBytes   int64
	EnableFullDuplex     bool
	AllowedEncodings     []string
}

func (c PayloadConfig) withDefaults() PayloadConfig {
	if c.MaxDecompressedBytes <= 0 {
		c.MaxDecompressedBytes = DefaultMaxDecompressedBytes
	}
	if c.MaxCompressedBytes <= 0 {
		if c.MaxDecompressedBytes < DefaultMaxCompressedBytes {
			c.MaxCompressedBytes = c.MaxDecompressedBytes
		} else {
			c.MaxCompressedBytes = DefaultMaxCompressedBytes
		}
	}
	if len(c.AllowedEncodings) == 0 {
		c.AllowedEncodings = []string{"gzip", "deflate", "identity"}
	}
	return c
}

// WithPayloadHandling enables zip-bomb-safe request decompression and optional
// full-duplex streaming on App.Handler.
func WithPayloadHandling(cfg ...PayloadConfig) HandlerOption {
	return handlerOptFn(func(c *handlerConfig) {
		c.middlewares = append(c.middlewares, PayloadMiddleware(cfg...))
	})
}

// PayloadMiddleware wraps next with zip-bomb-safe gzip/deflate request
// decompression, unsupported encoding rejection, and optional full-duplex
// HTTP/2 & HTTP/3 streaming support.
func PayloadMiddleware(cfg ...PayloadConfig) func(http.Handler) http.Handler {
	var c PayloadConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	c = c.withDefaults()

	allowed := make(map[string]struct{}, len(c.AllowedEncodings))
	for _, enc := range c.AllowedEncodings {
		norm := strings.ToLower(strings.TrimSpace(enc))
		if norm != "" {
			allowed[norm] = struct{}{}
		}
	}

	return func(next http.Handler) http.Handler {
		if next == nil {
			return nil
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c.EnableFullDuplex {
				_ = EnableFullDuplexPayload(w)
			}

			// RFC 9110 §8.4: inspect every Content-Encoding header line and
			// comma-separated coding token so "identity" followed by "gzip" or
			// stacked encodings cannot bypass decompression or zip-bomb limits.
			encodings := parseContentEncodings(r.Header.Values("Content-Encoding"))
			if len(encodings) > 0 {
				var layers []string
				for _, enc := range encodings {
					if _, ok := allowed[enc]; !ok {
						writeCodedError(w, http.StatusUnsupportedMediaType, errcode.RPCBadRequest, "unsupported content-encoding: "+enc)
						return
					}
					if enc != "identity" {
						layers = append(layers, enc)
					}
				}
				if len(layers) > maxContentEncodingLayers {
					writeCodedError(w, http.StatusUnsupportedMediaType, errcode.RPCBadRequest, "too many content-encoding layers")
					return
				}
				if len(layers) > 0 {
					var data []byte
					if r.Body != nil {
						origBody := http.MaxBytesReader(w, r.Body, c.MaxCompressedBytes)
						r.Body = origBody
						var src io.ReadCloser = origBody
						// Decode in reverse order: last coding was applied outermost.
						for i := len(layers) - 1; i >= 0; i-- {
							var status int
							var code errcode.Code
							var msg string
							data, status, code, msg = readBoundedDecompressed(src, layers[i], c.MaxDecompressedBytes)
							if status != 0 {
								_ = origBody.Close()
								writeCodedError(w, status, code, msg)
								return
							}
							src = io.NopCloser(bytes.NewReader(data))
						}
						_ = origBody.Close()
					}
					r.Body = io.NopCloser(bytes.NewReader(data))
					r.ContentLength = int64(len(data))
					r.Header.Del("Content-Encoding")
				}
			}

			next.ServeHTTP(wrapProtoWriter(w, r), r)
		})
	}
}

func readBoundedDecompressed(body io.ReadCloser, enc string, maxBytes int64) ([]byte, int, errcode.Code, string) {
	if body == nil {
		return nil, 0, "", ""
	}

	var reader io.ReadCloser
	switch enc {
	case "gzip":
		gr, err := gzip.NewReader(body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return nil, http.StatusRequestEntityTooLarge, errcode.RPCTooLarge, "compressed request payload exceeds limit"
			}
			return nil, http.StatusBadRequest, errcode.RPCBadRequest, "malformed gzip request payload"
		}
		reader = gr
	case "deflate":
		reader = flate.NewReader(body)
	default:
		return nil, http.StatusUnsupportedMediaType, errcode.RPCBadRequest, "unsupported content-encoding: " + enc
	}
	defer func() {
		_ = reader.Close()
	}()

	limited := io.LimitReader(reader, maxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, http.StatusRequestEntityTooLarge, errcode.RPCTooLarge, "compressed request payload exceeds limit"
		}
		return nil, http.StatusBadRequest, errcode.RPCBadRequest, "malformed " + enc + " request payload"
	}
	if int64(len(data)) > maxBytes {
		return nil, http.StatusRequestEntityTooLarge, errcode.RPCTooLarge, "decompressed request payload exceeds limit"
	}
	return data, 0, "", ""
}

func writeCodedError(w http.ResponseWriter, status int, code errcode.Code, msg string) {
	coded := errcode.New(code, msg, nil)
	body, err := json.Marshal(struct {
		Code    errcode.Code `json:"code"`
		Message string       `json:"message"`
	}{
		Code:    coded.Code,
		Message: coded.Message,
	})
	if err != nil {
		http.Error(w, msg, status)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// EnableFullDuplexPayload enables full-duplex bidirectional streaming on
// HTTP/2 and HTTP/3 responses using http.NewResponseController.
func EnableFullDuplexPayload(w http.ResponseWriter) error {
	if w == nil {
		return errcode.New(errcode.RPCBadRequest, "nil http.ResponseWriter", nil)
	}
	return http.NewResponseController(w).EnableFullDuplex()
}

// DeclareTrailers announces HTTP/2 and HTTP/3 trailing header names before
// headers are flushed.
func DeclareTrailers(w http.ResponseWriter, names ...string) {
	if w == nil {
		return
	}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			w.Header().Add("Trailer", name)
		}
	}
}

// SetTrailer sets an HTTP/2 or HTTP/3 trailing header value using Go's
// http.TrailerPrefix convention so it is emitted in the trailing HEADERS frame.
func SetTrailer(w http.ResponseWriter, key, val string) {
	if w == nil {
		return
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	w.Header().Set(http.TrailerPrefix+key, val)
}

// IsExtendedConnect reports whether r is an HTTP/2 or HTTP/3 Extended CONNECT
// request (RFC 8441 / RFC 9220) or an HTTP/1.1 Upgrade request matching protocol
// (for example, "websocket" or "webtransport"). When protocol is empty, any
// valid Extended CONNECT or Upgrade request returns true.
func IsExtendedConnect(r *http.Request, protocol string) bool {
	if r == nil {
		return false
	}
	want := strings.ToLower(strings.TrimSpace(protocol))

	if r.Method == http.MethodConnect {
		proto := strings.TrimSpace(r.Header.Get(":protocol"))
		if proto == "" {
			proto = strings.TrimSpace(r.Header.Get("Protocol"))
		}
		if proto == "" {
			return false
		}
		if want == "" {
			return true
		}
		return strings.EqualFold(proto, want)
	}

	up := strings.TrimSpace(r.Header.Get("Upgrade"))
	if up != "" && headersContainToken(r.Header.Values("Connection"), "upgrade") {
		if want == "" {
			return true
		}
		return strings.EqualFold(up, want)
	}
	return false
}

func parseContentEncodings(values []string) []string {
	var out []string
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			if tok := strings.ToLower(strings.TrimSpace(part)); tok != "" {
				out = append(out, tok)
			}
		}
	}
	return out
}

func headersContainSubstringFold(values []string, substr string) bool {
	for _, v := range values {
		if strings.Contains(strings.ToLower(v), substr) {
			return true
		}
	}
	return false
}

func headersContainToken(values []string, token string) bool {
	for _, v := range values {
		if headerContainsToken(v, token) {
			return true
		}
	}
	return false
}

func headerContainsToken(headerVal, token string) bool {
	for _, part := range strings.Split(headerVal, ",") {
		if strings.EqualFold(strings.TrimSpace(part), token) {
			return true
		}
	}
	return false
}

// DetectHTTPProtocol returns the wire protocol label for r: "h3", "h2", "h2c",
// or "http/1.1".
func DetectHTTPProtocol(r *http.Request) string {
	if r == nil {
		return "http/1.1"
	}
	switch r.ProtoMajor {
	case 3:
		return "h3"
	case 2:
		if r.TLS != nil {
			return "h2"
		}
		return "h2c"
	default:
		return "http/1.1"
	}
}

type protoResponseWriter struct {
	http.ResponseWriter
	protoMajor int
}

func wrapProtoWriter(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
	if w == nil || r == nil {
		return w
	}
	if _, ok := w.(*protoResponseWriter); ok {
		return w
	}
	return &protoResponseWriter{
		ResponseWriter: w,
		protoMajor:     r.ProtoMajor,
	}
}

func (p *protoResponseWriter) ProtoMajor() int {
	return p.protoMajor
}

func (p *protoResponseWriter) Unwrap() http.ResponseWriter {
	return p.ResponseWriter
}
