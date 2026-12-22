//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/peerctx"
)

const (
	defaultPingInterval       = 15 * time.Second
	defaultStreamWriteTimeout = 15 * time.Second
	defaultStreamMaxBuffer    = 64
)

var (
	// ErrStreamBufferOverflow is returned when a slow SSE client exceeds the
	// bounded stream buffer capacity and write deadline.
	ErrStreamBufferOverflow = errors.New("rpc: stream buffer overflow")
	// ErrStreamWriteTimeout is returned when writing an SSE frame exceeds the
	// configured per-event write deadline.
	ErrStreamWriteTimeout = errors.New("rpc: stream write timeout")
)

// Call describes an RPC invocation passed through server Middleware and Handlers,
// both over HTTP and during in-process SSR dispatch.
type Call struct {
	Name       string
	Kind       ProcedureKind
	IsSSR      bool
	IsLocal    bool
	RequestID  string
	Headers    http.Header
	RemoteAddr string
	// ClientAddr is the client address validated by app.ResolvePeer. It is set
	// only by a handler built with WithResolvedPeer and only for a request that
	// ResolvePeer resolved; otherwise it is empty and RemoteAddr is the only
	// peer information. It is never read from a request header.
	ClientAddr string
}

// HandlerFunc is the uniform server-side RPC handler signature.
type HandlerFunc func(ctx context.Context, call *Call, in any) (any, error)

// Middleware wraps a HandlerFunc for both HTTP and SSR in-process dispatch.
type Middleware func(next HandlerFunc) HandlerFunc

type requestIDKey struct{}

// WithRequestID attaches an application request ID to a context for Invoke.
// This keeps local identity and tracing metadata in context without relying on
// caller-controlled transport headers.
func WithRequestID(ctx context.Context, requestID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, requestIDKey{}, sanitizeRequestID(requestID))
}

// Invoke runs a registered query or action through its registry middleware and
// server handler without crossing an HTTP or client transport boundary.
// The procedure must be the exact definition registered in reg. SSR contexts
// retain their read-only action restrictions through the normal Call path.
func Invoke[In, Out any](ctx context.Context, reg Registrar, proc Procedure[In, Out], in In) (Out, error) {
	var zero Out
	if ctx == nil {
		ctx = context.Background()
	}
	if reg == nil || reg.RPCRegistry() == nil || proc == nil || proc.meta() == nil {
		return zero, errcode.New(errcode.RPCUnregistered, "invalid local rpc invocation", nil)
	}
	r := reg.RPCRegistry()
	m := proc.meta()
	if binding, ok := reg.(*Binding); ok {
		if m = binding.resolve(m); m == nil {
			return zero, errcode.New(errcode.RPCUnregistered, "rpc procedure is not active in binding: "+proc.Name(), nil)
		}
	}
	r.mu.RLock()
	registered := r.procs[m.name]
	if registered != m || m.handler == nil || m.kind > KindAction {
		r.mu.RUnlock()
		return zero, errcode.New(errcode.RPCUnregistered, "rpc procedure is not registered for local invocation: "+m.name, nil)
	}
	mws := make([]Middleware, 0, len(r.middlewares))
	for _, raw := range r.middlewares {
		if mw, ok := raw.(Middleware); ok {
			mws = append(mws, mw)
		}
	}
	handler := m.handler.(HandlerFunc)
	r.mu.RUnlock()
	requestID, _ := ctx.Value(requestIDKey{}).(string)
	if IsSSR(ctx) && m.kind == KindAction {
		return zero, errcode.New(errcode.RPCActionInSSR, "actions cannot be invoked during SSR", nil)
	}
	call := &Call{Name: m.name, Kind: m.kind, IsLocal: true, RequestID: requestID}
	out, err := invokeWithMiddleware(ctx, call, in, handler, mws)
	if err != nil {
		return zero, err
	}
	result, ok := out.(Out)
	if !ok {
		return zero, errcode.New(errcode.RPCInternal, "local rpc handler returned an unexpected type", nil)
	}
	return result, nil
}

// StreamWriter writes typed Server-Sent Events frames to an open stream.
type StreamWriter[Out any] struct {
	session *sseStreamSession
	codec   Codec
}

// Send writes a typed message frame without an explicit event ID.
func (w *StreamWriter[Out]) Send(v Out) error {
	return w.SendWithID("", v)
}

// SendWithID writes a typed message frame with an explicit SSE event id.
func (w *StreamWriter[Out]) SendWithID(id string, v Out) error {
	if w == nil || w.session == nil {
		return errcode.New(errcode.RPCInternal, "stream closed", nil)
	}
	if w.session.closed.Load() {
		return w.session.closeErr()
	}
	if w.codec == nil {
		return errcode.New(errcode.RPCInternal, "stream codec is nil", nil)
	}
	payload, err := w.codec.Marshal(v)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if id != "" {
		buf.WriteString("id: ")
		buf.WriteString(sanitizeSSELine(id))
		buf.WriteByte('\n')
	}
	buf.WriteString("event: data\n")
	buf.WriteString("data: ")
	buf.Write(bytes.ReplaceAll(payload, []byte("\n"), []byte("\ndata: ")))
	buf.WriteString("\n\n")
	return w.session.enqueue(buf.Bytes())
}

func sanitizeSSELine(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

type lastEventIDKey struct{}

// LastEventID returns the Last-Event-ID header sent by a reconnecting SSE
// client, if any.
func LastEventID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(lastEventIDKey{}).(string)
	return v
}

// WithMiddleware registers one or more Middleware functions on r. They run in registration
// order on both HTTP requests and in-process SSR dispatches.
func WithMiddleware(r Registrar, mw ...Middleware) {
	if r == nil {
		panic(errcode.New(errcode.RPCUnregistered, "rpc registrar is nil", nil))
	}
	if b, ok := r.(*Binding); ok {
		b.use(mw)
		return
	}
	reg := r.RPCRegistry()
	reg.mu.Lock()
	defer reg.mu.Unlock()
	for _, m := range mw {
		if m != nil {
			reg.middlewares = append(reg.middlewares, m)
		}
	}
}

// Handle registers a server-side handler for a QueryDef or ActionDef. On a
// *Binding the handler is staged on the binding's own copy of the procedure and
// the shared declaration is not written.
func Handle[In, Out any](r Registrar, proc Procedure[In, Out], fn func(context.Context, In) (Out, error)) {
	if r == nil || proc == nil || fn == nil {
		panic(errcode.New(errcode.RPCUnregistered, "invalid rpc.Handle arguments", nil))
	}
	m := proc.meta()
	if b, ok := r.(*Binding); ok {
		b.bind(m, proc.Name(), func(t *procMeta) { attachHandler(t, fn) })
		return
	}
	if m == nil || m.reg != r.RPCRegistry() {
		panic(errcode.New(errcode.RPCUnregistered, "procedure does not belong to target registry: "+proc.Name(), nil))
	}
	attachHandler(m, fn)
}

func attachHandler[In, Out any](m *procMeta, fn func(context.Context, In) (Out, error)) {
	m.decode = func(raw []byte) (any, error) {
		var in In
		if len(bytes.TrimSpace(raw)) == 0 {
			return in, nil
		}
		if err := m.codec.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		return in, nil
	}
	m.encode = func(out any) ([]byte, error) {
		if out == nil {
			var zero Out
			return m.codec.Marshal(zero)
		}
		return m.codec.Marshal(out.(Out))
	}
	m.handler = HandlerFunc(func(ctx context.Context, _ *Call, rawIn any) (any, error) {
		var in In
		if rawIn != nil {
			in = rawIn.(In)
		}
		return fn(ctx, in)
	})
}

// HandleStream registers a server-side SSE handler for a StreamDef. On a
// *Binding it is staged like Handle.
func HandleStream[In, Out any](r Registrar, proc *StreamDef[In, Out], fn func(context.Context, In, *StreamWriter[Out]) error) {
	if r == nil || proc == nil || fn == nil {
		panic(errcode.New(errcode.RPCUnregistered, "invalid rpc.HandleStream arguments", nil))
	}
	m := proc.meta()
	if b, ok := r.(*Binding); ok {
		b.bind(m, proc.Name(), func(t *procMeta) { attachStream(t, fn) })
		return
	}
	if m == nil || m.reg != r.RPCRegistry() {
		panic(errcode.New(errcode.RPCUnregistered, "stream does not belong to target registry: "+proc.Name(), nil))
	}
	attachStream(m, fn)
}

func attachStream[In, Out any](m *procMeta, fn func(context.Context, In, *StreamWriter[Out]) error) {
	m.decode = func(raw []byte) (any, error) {
		var in In
		if len(bytes.TrimSpace(raw)) == 0 {
			return in, nil
		}
		if err := m.codec.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		return in, nil
	}
	m.stream = func(ctx context.Context, rawIn any, swAny any) error {
		var in In
		if rawIn != nil {
			in = rawIn.(In)
		}
		sw := swAny.(*StreamWriter[Out])
		return fn(ctx, in, sw)
	}
	m.handler = HandlerFunc(func(ctx context.Context, _ *Call, rawIn any) (any, error) {
		return rawIn, nil
	})
	// Factory helper stored on stream writer creation.
	m.encode = func(any) ([]byte, error) { return nil, nil }
	m.streamFactory = func(session *sseStreamSession, codec Codec) any {
		return &StreamWriter[Out]{
			session: session,
			codec:   codec,
		}
	}
}

// ValidateCompleteness verifies that every registered procedure in r has a
// server handler attached, panicking with errcode.RPCUnregistered otherwise.
func (r *Registry) ValidateCompleteness() {
	if r == nil {
		panic(errcode.New(errcode.RPCUnregistered, "rpc registry is nil", nil))
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, name := range r.order {
		m := r.procs[name]
		if m == nil || m.handler == nil {
			panic(errcode.New(errcode.RPCUnregistered, "missing server handler for rpc procedure: "+name, nil))
		}
	}
}

type httpHandlerConfig struct {
	resolvedPeer       bool
	trustedOrigins     []string
	buildID            string
	errorLogger        func(requestID string, err error)
	logger             *slog.Logger
	pingInterval       time.Duration
	streamWriteTimeout time.Duration
	streamMaxBuffer    int
	uploadAdmission    func(context.Context, *http.Request) error
	streamGuard        streamGuardConfig
}

// HTTPHandlerOption configures Registry.HTTPHandler.
type HTTPHandlerOption func(*httpHandlerConfig)

// WithUploadAdmission adds a request-level authorization check before upload
// bodies are read. It runs after the existing method and cross-origin checks;
// decoded resource authorization remains the responsibility of RPC middleware.
func WithUploadAdmission(fn func(context.Context, *http.Request) error) HTTPHandlerOption {
	return func(c *httpHandlerConfig) { c.uploadAdmission = fn }
}

// WithTrustedOrigins adds trusted cross-origin origins to http.CrossOriginProtection.
func WithTrustedOrigins(origins ...string) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		c.trustedOrigins = append(c.trustedOrigins, origins...)
	}
}

// WithBuildID sets the X-FW-Build header value emitted on RPC responses.
func WithBuildID(buildID string) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		c.buildID = buildID
	}
}

// WithErrorLogger overrides the server-side logger for unexpected internal errors.
func WithErrorLogger(fn func(requestID string, err error)) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		c.errorLogger = fn
	}
}

// WithLogger attaches a structured *slog.Logger for RPC security and
// operational events (CSRF rejections, payload size rejections, rate/load
// limits, build skew rejections, handler errors, and recovered panics).
func WithLogger(l *slog.Logger) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		c.logger = l
	}
}

// WithPingInterval overrides the SSE keep-alive comment interval (default 15s).
func WithPingInterval(d time.Duration) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		if d > 0 {
			c.pingInterval = d
		}
	}
}

// WithStreamWriteTimeout sets the per-event write deadline and buffer backpressure
// timeout for SSE streams (default 15s). Stalled or slow SSE clients exceeding
// this deadline are terminated cleanly.
func WithStreamWriteTimeout(d time.Duration) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		if d > 0 {
			c.streamWriteTimeout = d
		}
	}
}

// WithStreamMaxBuffer sets the maximum number of SSE frames buffered per open
// stream before applying backpressure and closing stalled consumers (default 64).
func WithStreamMaxBuffer(n int) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		if n > 0 {
			c.streamMaxBuffer = n
		}
	}
}

var reqCounter atomic.Uint64

const maxRequestIDLen = 128

func nextRequestID() string {
	n := reqCounter.Add(1)
	return "req-" + strconv.FormatUint(n, 36)
}

func sanitizeRequestID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxRequestIDLen {
		return ""
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < 0x20 || b == 0x7f {
			return ""
		}
	}
	return s
}

func requestIDFromRequest(req *http.Request) string {
	if req != nil {
		if v := sanitizeRequestID(req.Header.Get("X-FW-Request-ID")); v != "" {
			return v
		}
		if v := sanitizeRequestID(req.Header.Get("X-FW-Correlation-ID")); v != "" {
			return v
		}
	}
	return nextRequestID()
}

func rpcProcedureFromPath(path string) string {
	name := strings.TrimPrefix(path, "/_fw/rpc/")
	return strings.TrimPrefix(name, "/")
}

func logStatusError(ctx context.Context, logger *slog.Logger, se *StatusError, status int, procedure, reqID string) {
	if logger == nil || se == nil {
		return
	}
	switch status {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		logger.WarnContext(ctx, "rpc rate limited",
			"event", "rate_limited",
			"code", se.Code,
			"status", status,
			"procedure", procedure,
			"request_id", reqID,
		)
	case http.StatusUpgradeRequired:
		logger.InfoContext(ctx, "rpc build skew rejected",
			"event", "build_skew_rejected",
			"code", se.Code,
			"status", status,
			"procedure", procedure,
			"request_id", reqID,
		)
	}
}

func logInternalRPCError(ctx context.Context, logger *slog.Logger, procedure, reqID string, err error) {
	if logger == nil || err == nil {
		return
	}
	event := "rpc_error"
	msg := "rpc handler error"
	var pe *rpcPanicError
	if errors.As(err, &pe) {
		event = "rpc_panic"
		msg = "rpc handler panic recovered"
	}
	logger.ErrorContext(ctx, msg,
		"event", event,
		"code", string(errcode.RPCInternal),
		"procedure", procedure,
		"request_id", reqID,
		"error", err.Error(),
	)
}

// HTTPHandler returns an http.Handler serving /_fw/rpc/<name> for all
// registered procedures. It validates handler completeness at startup.
func (r *Registry) HTTPHandler(opts ...HTTPHandlerOption) http.Handler {
	r.ValidateCompleteness()

	cfg := httpHandlerConfig{
		buildID:            "dev",
		pingInterval:       defaultPingInterval,
		streamWriteTimeout: defaultStreamWriteTimeout,
		streamMaxBuffer:    defaultStreamMaxBuffer,
		errorLogger: func(requestID string, err error) {
			log.Printf("rpc internal error request_id=%s err=%v", requestID, err)
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	cop := http.NewCrossOriginProtection()
	trustedSet := make(map[string]struct{}, len(cfg.trustedOrigins))
	for _, origin := range cfg.trustedOrigins {
		if origin == "" {
			continue
		}
		_ = cop.AddTrustedOrigin(origin)
		trustedSet[origin] = struct{}{}
	}
	deny := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if cfg.buildID != "" {
			w.Header().Set("X-FW-Build", cfg.buildID)
		}
		if cfg.logger != nil {
			reqID := requestIDFromRequest(req)
			securityLogger(cfg.logger, cfg.resolvedPeer, req).WarnContext(req.Context(), "rpc security rejection",
				"event", "csrf_rejected",
				"code", string(errcode.RPCCSRF),
				"procedure", rpcProcedureFromPath(req.URL.Path),
				"origin", req.Header.Get("Origin"),
				"sec_fetch_site", req.Header.Get("Sec-Fetch-Site"),
				"request_id", reqID,
			)
		}
		writeJSONError(w, http.StatusForbidden, &StatusError{
			Status:  http.StatusForbidden,
			Code:    string(errcode.RPCCSRF),
			Message: "cross-origin request blocked",
		})
	})
	cop.SetDenyHandler(deny)

	core := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if cfg.buildID != "" {
			w.Header().Set("X-FW-Build", cfg.buildID)
		}

		name := rpcProcedureFromPath(req.URL.Path)
		if name == "" {
			writeJSONError(w, http.StatusNotFound, &StatusError{
				Status:  http.StatusNotFound,
				Code:    string(errcode.RPCUnregistered),
				Message: "rpc procedure not found",
			})
			return
		}

		r.mu.RLock()
		m := r.procs[name]
		mws := make([]Middleware, 0, len(r.middlewares))
		for _, raw := range r.middlewares {
			if mw, ok := raw.(Middleware); ok {
				mws = append(mws, mw)
			}
		}
		r.mu.RUnlock()

		if m == nil {
			writeJSONError(w, http.StatusNotFound, &StatusError{
				Status:  http.StatusNotFound,
				Code:    string(errcode.RPCUnregistered),
				Message: "rpc procedure not found",
			})
			return
		}

		reqID := requestIDFromRequest(req)
		if m.kind == KindUpload {
			serveUpload(w, req, m, mws, reqID, cfg.errorLogger, cfg.logger, cfg.uploadAdmission, cfg.resolvedPeer)
			return
		}
		var rawBody []byte

		switch req.Method {
		case http.MethodPost:
			w.Header().Set("Cache-Control", "no-store")
			ct := req.Header.Get("Content-Type")
			mediaType, _, err := mime.ParseMediaType(ct)
			if err != nil || mediaType != "application/json" {
				writeJSONError(w, http.StatusUnsupportedMediaType, &StatusError{
					Status:  http.StatusUnsupportedMediaType,
					Code:    string(errcode.RPCBadRequest),
					Message: "Content-Type must be application/json",
				})
				return
			}
			limited := http.MaxBytesReader(w, req.Body, m.maxBodyBytes)
			rawBody, err = io.ReadAll(limited)
			if err != nil {
				var maxErr *http.MaxBytesError
				if errors.As(err, &maxErr) {
					if cfg.logger != nil {
						cfg.logger.WarnContext(req.Context(), "rpc payload too large",
							"event", "payload_too_large",
							"code", string(errcode.RPCTooLarge),
							"procedure", m.name,
							"request_id", reqID,
						)
					}
					writeJSONError(w, http.StatusRequestEntityTooLarge, &StatusError{
						Status:  http.StatusRequestEntityTooLarge,
						Code:    string(errcode.RPCTooLarge),
						Message: "request body exceeds limit",
					})
					return
				}
				writeJSONError(w, http.StatusBadRequest, &StatusError{
					Status:  http.StatusBadRequest,
					Code:    string(errcode.RPCBadRequest),
					Message: "failed to read request body",
				})
				return
			}

		case http.MethodGet:
			if m.kind != KindQuery || !m.allowGET {
				writeJSONError(w, http.StatusMethodNotAllowed, &StatusError{
					Status:  http.StatusMethodNotAllowed,
					Code:    string(errcode.RPCBadRequest),
					Message: "method not allowed",
				})
				return
			}
			if sfs := req.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "same-site" && sfs != "none" {
				origin := req.Header.Get("Origin")
				if _, ok := trustedSet[origin]; !ok {
					if cfg.logger != nil {
						securityLogger(cfg.logger, cfg.resolvedPeer, req).WarnContext(req.Context(), "rpc security rejection",
							"event", "csrf_rejected",
							"code", string(errcode.RPCCSRF),
							"procedure", m.name,
							"origin", origin,
							"sec_fetch_site", sfs,
							"request_id", reqID,
						)
					}
					writeJSONError(w, http.StatusForbidden, &StatusError{
						Status:  http.StatusForbidden,
						Code:    string(errcode.RPCCSRF),
						Message: "cross-site GET request blocked",
					})
					return
				}
			}
			if m.maxGETBytes > 0 && len(req.URL.RawQuery) > m.maxGETBytes {
				if cfg.logger != nil {
					cfg.logger.WarnContext(req.Context(), "rpc payload too large",
						"event", "payload_too_large",
						"code", string(errcode.RPCTooLarge),
						"procedure", m.name,
						"request_id", reqID,
					)
				}
				writeJSONError(w, http.StatusRequestEntityTooLarge, &StatusError{
					Status:  http.StatusRequestEntityTooLarge,
					Code:    string(errcode.RPCTooLarge),
					Message: "GET query exceeds MaxGETBytes",
				})
				return
			}
			if m.publicCacheable {
				w.Header().Set("Cache-Control", "public")
			} else {
				w.Header().Set("Cache-Control", "private")
			}
			// A malformed query (for example ?in=%ZZ) is a client error; it must
			// not reach the handler as an empty input.
			query, qErr := url.ParseQuery(req.URL.RawQuery)
			if qErr != nil {
				writeJSONError(w, http.StatusBadRequest, &StatusError{
					Status:  http.StatusBadRequest,
					Code:    string(errcode.RPCBadRequest),
					Message: "malformed query string",
				})
				return
			}
			if qVal := query.Get("in"); qVal != "" {
				rawBody = []byte(qVal)
			}

		default:
			writeJSONError(w, http.StatusMethodNotAllowed, &StatusError{
				Status:  http.StatusMethodNotAllowed,
				Code:    string(errcode.RPCBadRequest),
				Message: "method not allowed",
			})
			return
		}

		if len(rawBody) > 0 {
			if err := checkJSONDepth(rawBody, maxJSONDepth); err != nil {
				writeJSONError(w, http.StatusBadRequest, &StatusError{
					Status:  http.StatusBadRequest,
					Code:    string(errcode.RPCBadRequest),
					Message: err.Error(),
				})
				return
			}
		}

		decodedIn, err := m.decode(rawBody)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, &StatusError{
				Status:  http.StatusBadRequest,
				Code:    string(errcode.RPCBadRequest),
				Message: "malformed rpc input",
			})
			return
		}

		call := &Call{
			Name:       m.name,
			Kind:       m.kind,
			IsSSR:      false,
			RequestID:  reqID,
			Headers:    req.Header.Clone(),
			RemoteAddr: req.RemoteAddr,
			ClientAddr: resolvedClientAddr(cfg.resolvedPeer, req),
		}

		if m.kind == KindStream {
			if !admitStream(w, req, m, call, &cfg) {
				return
			}
			serveStream(w, req, m, mws, call, decodedIn, cfg.pingInterval, cfg.streamWriteTimeout, cfg.streamMaxBuffer, cfg.errorLogger, cfg.logger, cfg.streamGuard.delivery(call))
			return
		}

		hdrBuf := NewSSRHeaderBuffer()
		ctx, cancel := context.WithTimeout(WithSSRHeaders(req.Context(), hdrBuf, req.Host), m.timeout)
		defer cancel()

		out, err := invokeWithMiddleware(ctx, call, decodedIn, m.handler.(HandlerFunc), mws)
		if err != nil {
			var se *StatusError
			if errors.As(err, &se) && se != nil {
				status := se.Status
				if status < 100 || status > 599 {
					status = http.StatusBadRequest
				}
				logStatusError(req.Context(), cfg.logger, se, status, m.name, reqID)
				// Headers and cookies the handler set before failing still apply
				// to the error response (for example a Retry-After or a cookie
				// clear), so flush the buffer before writing the status.
				hdrBuf.FlushTo(w.Header())
				writeJSONError(w, status, se)
				return
			}
			if errors.Is(err, context.DeadlineExceeded) {
				writeSanitizedError(w, http.StatusGatewayTimeout, string(errcode.RPCTimeout), reqID)
				return
			}
			logInternalRPCError(req.Context(), cfg.logger, m.name, reqID, err)
			if cfg.errorLogger != nil {
				cfg.errorLogger(reqID, err)
			}
			writeSanitizedError(w, http.StatusInternalServerError, "internal_error", reqID)
			return
		}

		encodedOut, err := m.encode(out)
		if err != nil {
			logInternalRPCError(req.Context(), cfg.logger, m.name, reqID, err)
			if cfg.errorLogger != nil {
				cfg.errorLogger(reqID, err)
			}
			writeSanitizedError(w, http.StatusInternalServerError, "internal_error", reqID)
			return
		}

		hdrBuf.FlushTo(w.Header())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(encodedOut)
	})

	if cfg.resolvedPeer {
		return resolvedPeerCSRF(cop, core, deny)
	}
	return cop.Handler(core)
}

type rpcPanicError struct {
	cause error
}

func (e *rpcPanicError) Error() string {
	return e.cause.Error()
}

func invokeWithMiddleware(ctx context.Context, call *Call, in any, base HandlerFunc, mws []Middleware) (out any, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			var cause error
			if e, ok := rec.(error); ok {
				cause = e
			} else {
				cause = errcode.New(errcode.RPCInternal, "panic in rpc handler", nil)
			}
			err = &rpcPanicError{cause: cause}
		}
	}()
	h := base
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h(withCall(ctx, call), call, in)
}

type sseStreamSession struct {
	ctx          context.Context
	cancel       context.CancelFunc
	writeTimeout time.Duration

	queue    chan []byte
	abortCh  chan struct{}
	finishCh chan struct{}
	doneCh   chan struct{}

	guard  *streamGuard
	closed atomic.Bool
	mu     sync.Mutex
	err    error
	aClose sync.Once
	fClose sync.Once
}

func newSSEStreamSession(ctx context.Context, cancel context.CancelFunc, maxBuffer int, writeTimeout time.Duration) *sseStreamSession {
	if maxBuffer <= 0 {
		maxBuffer = defaultStreamMaxBuffer
	}
	if writeTimeout <= 0 {
		writeTimeout = defaultStreamWriteTimeout
	}
	return &sseStreamSession{
		ctx:          ctx,
		cancel:       cancel,
		writeTimeout: writeTimeout,
		queue:        make(chan []byte, maxBuffer),
		abortCh:      make(chan struct{}),
		finishCh:     make(chan struct{}),
		doneCh:       make(chan struct{}),
	}
}

func (s *sseStreamSession) fail(err error) {
	if s == nil {
		return
	}
	if err == nil {
		err = errcode.New(errcode.RPCInternal, "stream closed", nil)
	}
	s.mu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.mu.Unlock()
	s.closed.Store(true)
	if s.abortCh != nil {
		s.aClose.Do(func() { close(s.abortCh) })
	}
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *sseStreamSession) finish() {
	if s == nil {
		return
	}
	s.closed.Store(true)
	if s.finishCh != nil {
		s.fClose.Do(func() { close(s.finishCh) })
	}
}

func (s *sseStreamSession) closeErr() error {
	if s == nil {
		return errcode.New(errcode.RPCInternal, "stream closed", nil)
	}
	s.mu.Lock()
	err := s.err
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return errcode.New(errcode.RPCInternal, "stream closed", nil)
}

func (s *sseStreamSession) enqueue(frame []byte) error {
	if s == nil {
		return errcode.New(errcode.RPCInternal, "stream closed", nil)
	}
	if s.closed.Load() || s.ctx == nil || s.queue == nil || s.abortCh == nil {
		return s.closeErr()
	}
	select {
	case <-s.abortCh:
		return s.closeErr()
	case <-s.ctx.Done():
		return s.ctx.Err()
	default:
	}

	select {
	case s.queue <- frame:
		return nil
	case <-s.abortCh:
		return s.closeErr()
	case <-s.ctx.Done():
		return s.ctx.Err()
	default:
	}

	timer := time.NewTimer(s.writeTimeout)
	defer timer.Stop()

	select {
	case s.queue <- frame:
		return nil
	case <-s.abortCh:
		return s.closeErr()
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-timer.C:
		s.fail(ErrStreamBufferOverflow)
		return ErrStreamBufferOverflow
	}
}

func (s *sseStreamSession) enqueuePing() {
	if s == nil || s.closed.Load() || s.ctx == nil || s.queue == nil {
		return
	}
	select {
	case <-s.abortCh:
	case <-s.ctx.Done():
	case s.queue <- []byte(": ping\n\n"):
	default:
	}
}

func (s *sseStreamSession) writerLoop(w http.ResponseWriter, flusher http.Flusher) {
	if s == nil {
		return
	}
	if s.doneCh != nil {
		defer close(s.doneCh)
	}
	if s.ctx == nil || s.queue == nil || w == nil {
		return
	}
	rc := http.NewResponseController(w)

	writeFrame := func(frame []byte) bool {
		if s.writeTimeout > 0 {
			_ = rc.SetWriteDeadline(time.Now().Add(s.writeTimeout))
		}
		_, err := w.Write(frame)
		if err == nil && flusher != nil {
			flusher.Flush()
		}
		if err != nil {
			var ne net.Error
			if (errors.As(err, &ne) && ne.Timeout()) || errors.Is(err, context.DeadlineExceeded) {
				s.fail(ErrStreamWriteTimeout)
			} else {
				s.fail(err)
			}
			return false
		}
		return true
	}

	deliver := func(frame []byte) bool {
		if !s.guard.allow(s.ctx) {
			s.denyDelivery(writeFrame)
			return false
		}
		return writeFrame(frame)
	}

	for {
		select {
		case <-s.abortCh:
			return
		case <-s.ctx.Done():
			s.fail(s.ctx.Err())
			return
		case frame := <-s.queue:
			if !deliver(frame) {
				return
			}
		case <-s.finishCh:
			for {
				select {
				case <-s.abortCh:
					return
				case frame := <-s.queue:
					if !deliver(frame) {
						return
					}
				default:
					return
				}
			}
		}
	}
}

func serveStream(
	w http.ResponseWriter,
	req *http.Request,
	m *procMeta,
	mws []Middleware,
	call *Call,
	decodedIn any,
	pingInterval time.Duration,
	writeTimeout time.Duration,
	maxBuffer int,
	errorLogger func(string, error),
	logger *slog.Logger,
	guard *streamGuard,
) {
	ctx := req.Context()
	if lastID := req.Header.Get("Last-Event-ID"); lastID != "" {
		ctx = context.WithValue(ctx, lastEventIDKey{}, lastID)
	}
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()

	if writeTimeout <= 0 {
		writeTimeout = defaultStreamWriteTimeout
	}
	if maxBuffer <= 0 {
		maxBuffer = defaultStreamMaxBuffer
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(writeTimeout))
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}

	session := newSSEStreamSession(streamCtx, cancelStream, maxBuffer, writeTimeout)
	session.guard = guard
	go session.writerLoop(w, flusher)

	factory := m.streamFactory.(func(*sseStreamSession, Codec) any)
	swAny := factory(session, m.codec)

	stopPing := make(chan struct{})
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopPing:
				return
			case <-streamCtx.Done():
				return
			case <-session.abortCh:
				return
			case <-ticker.C:
				if session.closed.Load() {
					return
				}
				session.enqueuePing()
			}
		}
	}()

	base := HandlerFunc(func(hctx context.Context, _ *Call, in any) (any, error) {
		return nil, m.stream(hctx, in, swAny)
	})
	_, err := invokeWithMiddleware(streamCtx, call, decodedIn, base, mws)

	close(stopPing)
	<-pingDone

	if !session.closed.Load() {
		if err != nil {
			var payload []byte
			var se *StatusError
			if errors.As(err, &se) && se != nil {
				logStatusError(req.Context(), logger, se, se.Status, m.name, call.RequestID)
				payload, _ = json.Marshal(se)
			} else {
				logInternalRPCError(req.Context(), logger, m.name, call.RequestID, err)
				if errorLogger != nil {
					errorLogger(call.RequestID, err)
				}
				payload, _ = json.Marshal(map[string]string{
					"code":       "internal_error",
					"request_id": call.RequestID,
				})
			}
			var errBuf bytes.Buffer
			errBuf.WriteString("event: error\ndata: ")
			errBuf.Write(payload)
			errBuf.WriteString("\n\n")
			_ = session.enqueue(errBuf.Bytes())
		}
		_ = session.enqueue([]byte("event: end\ndata: {}\n\n"))
	}

	session.finish()
	<-session.doneCh
}

func writeJSONError(w http.ResponseWriter, status int, se *StatusError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(se)
}

func writeSanitizedError(w http.ResponseWriter, status int, code, requestID string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":       code,
		"request_id": requestID,
	})
}

// checkJSONDepth rejects JSON payloads whose object/array nesting exceeds maxDepth.
func checkJSONDepth(data []byte, maxDepth int) error {
	depth := 0
	inString := false
	escaped := false
	for _, b := range data {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{', '[':
			depth++
			if depth > maxDepth {
				return errcode.New(errcode.RPCBadRequest, "json nesting depth exceeds limit", nil)
			}
		case '}', ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return nil
}

// SSRHeaderBuffer buffers cookies and response headers written by RPC handlers
// during SSR before the initial HTML shell flushes.
type SSRHeaderBuffer struct {
	mu      sync.Mutex
	flushed bool
	headers http.Header
	cookies []*http.Cookie
}

// NewSSRHeaderBuffer creates an empty SSRHeaderBuffer.
func NewSSRHeaderBuffer() *SSRHeaderBuffer {
	return &SSRHeaderBuffer{
		headers: make(http.Header),
	}
}

// Flushed reports whether the buffer has already been flushed to the HTTP response.
func (b *SSRHeaderBuffer) Flushed() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	f := b.flushed
	b.mu.Unlock()
	return f
}

// FlushTo applies all buffered headers and cookies to dst and marks the buffer
// flushed so subsequent SetCookie/ResponseHeader calls return FW-SSR-HEADERS-FLUSHED.
func (b *SSRHeaderBuffer) FlushTo(dst http.Header) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.flushed {
		return
	}
	b.flushed = true
	if dst == nil {
		return
	}
	for k, vals := range b.headers {
		// Cache-Control is a single policy: the buffered value replaces any
		// default already on dst instead of being appended next to it.
		if http.CanonicalHeaderKey(k) == "Cache-Control" {
			if len(vals) > 0 {
				dst.Set(k, vals[len(vals)-1])
			}
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
	for _, c := range b.cookies {
		if v := c.String(); v != "" {
			dst.Add("Set-Cookie", v)
		}
	}
}

type ssrHeaderBufKey struct{}
type ssrHostKey struct{}

// WithSSRHeaders binds an *SSRHeaderBuffer (and optional request host) to ctx.
func WithSSRHeaders(ctx context.Context, buf *SSRHeaderBuffer, host string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = context.WithValue(ctx, ssrHeaderBufKey{}, buf)
	if host != "" {
		ctx = context.WithValue(ctx, ssrHostKey{}, host)
	}
	return ctx
}

func isLocalhostHost(host string) bool {
	if host == "" {
		return false
	}
	h := host
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		h = parsed
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// SetCookie buffers an HTTP cookie during SSR (defaulting HttpOnly: true,
// SameSite: Lax, Path: "/", and Secure: true off localhost), or returns
// errcode.SSRHeadersFlushed if called after the SSR shell has flushed.
func SetCookie(ctx context.Context, c *http.Cookie) error {
	if c == nil {
		return nil
	}
	buf, _ := ctx.Value(ssrHeaderBufKey{}).(*SSRHeaderBuffer)
	if buf == nil {
		return nil
	}
	cp := *c
	cp.HttpOnly = true
	if cp.SameSite == 0 {
		cp.SameSite = http.SameSiteLaxMode
	}
	if cp.Path == "" {
		cp.Path = "/"
	}
	host, _ := ctx.Value(ssrHostKey{}).(string)
	if !cp.Secure && !isLocalhostHost(host) {
		cp.Secure = true
	}

	buf.mu.Lock()
	defer buf.mu.Unlock()
	if buf.flushed {
		return errcode.New(errcode.SSRHeadersFlushed, "cannot set cookie after SSR headers flushed", nil)
	}
	buf.cookies = append(buf.cookies, &cp)
	return nil
}

// ResponseHeader buffers a response header during SSR, or returns
// errcode.SSRHeadersFlushed if called after the SSR shell has flushed.
func ResponseHeader(ctx context.Context, key, val string) error {
	buf, _ := ctx.Value(ssrHeaderBufKey{}).(*SSRHeaderBuffer)
	if buf == nil {
		return nil
	}
	buf.mu.Lock()
	defer buf.mu.Unlock()
	if buf.flushed {
		return errcode.New(errcode.SSRHeadersFlushed, "cannot set response header after SSR headers flushed", nil)
	}
	buf.headers.Set(key, val)
	return nil
}

// WithSSRDispatch configures ctx for in-process SSR RPC execution against reg,
// running the exact same Use middleware chain as HTTP requests while forbidding
// Action.Call during SSR GET.
func WithSSRDispatch(ctx context.Context, reg Registrar, req *http.Request) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	isGet := req == nil || req.Method == "" || req.Method == http.MethodGet
	ctx = context.WithValue(ctx, ssrModeKey{}, isGet)

	var headers http.Header
	var remoteAddr, clientAddr string
	if req != nil {
		headers = req.Header.Clone()
		remoteAddr = req.RemoteAddr
		clientAddr = resolvedClientAddr(peerctx.SSRLookup(ctx), req)
	} else {
		headers = make(http.Header)
	}
	reqID := requestIDFromRequest(req)

	dispatch := ssrDispatchFunc(func(dctx context.Context, m *procMeta, in any) (any, error) {
		registry := reg.RPCRegistry()
		if b, ok := reg.(*Binding); ok {
			if m = b.resolve(m); m == nil {
				return nil, errcode.New(errcode.RPCUnregistered, "rpc procedure is not active in binding", nil)
			}
		}
		if registry == nil || m.handler == nil {
			return nil, errcode.New(errcode.RPCUnregistered, "missing server handler for rpc procedure: "+m.name, nil)
		}
		registry.mu.RLock()
		mws := make([]Middleware, 0, len(registry.middlewares))
		for _, raw := range registry.middlewares {
			if mw, ok := raw.(Middleware); ok {
				mws = append(mws, mw)
			}
		}
		registry.mu.RUnlock()

		call := &Call{
			Name:       m.name,
			Kind:       m.kind,
			IsSSR:      true,
			RequestID:  reqID,
			Headers:    headers,
			RemoteAddr: remoteAddr,
			ClientAddr: clientAddr,
		}
		return invokeWithMiddleware(dctx, call, in, m.handler.(HandlerFunc), mws)
	})
	return context.WithValue(ctx, ssrDispatchKey{}, dispatch)
}

// IdempotencyStore persists action results keyed by scoped Idempotency-Key.
type IdempotencyStore interface {
	Get(ctx context.Context, key string) (val any, err error, ok bool)
	Set(ctx context.Context, key string, val any, err error, ttl time.Duration) error
}

type memIdempotencyEntry struct {
	val       any
	err       error
	expiresAt time.Time
}

// MemoryIdempotencyStore is a thread-safe in-memory IdempotencyStore for tests
// and single-instance deployments.
type MemoryIdempotencyStore struct {
	mu      sync.Mutex
	entries map[string]memIdempotencyEntry
}

// NewMemoryIdempotencyStore creates an empty MemoryIdempotencyStore.
func NewMemoryIdempotencyStore() *MemoryIdempotencyStore {
	return &MemoryIdempotencyStore{
		entries: make(map[string]memIdempotencyEntry),
	}
}

// Get returns a non-expired cached idempotency result.
func (s *MemoryIdempotencyStore) Get(_ context.Context, key string) (any, error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok {
		return nil, nil, false
	}
	if !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		delete(s.entries, key)
		return nil, nil, false
	}
	return e.val, e.err, true
}

// Set stores an idempotency result for ttl.
func (s *MemoryIdempotencyStore) Set(_ context.Context, key string, val any, err error, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	s.entries[key] = memIdempotencyEntry{
		val:       val,
		err:       err,
		expiresAt: exp,
	}
	return nil
}

// idempotencyNeverCached reports 4xx statuses that describe the caller's state
// rather than the request: 401 and 403 depend on credentials that may be renewed,
// and 409 is a conflict the client resolves and retries under the same key. The
// retry must reach the handler again, so these responses are not replayed.
func idempotencyNeverCached(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusConflict
}

// idemFlight is one in-flight keyed call. Duplicates wait on done and then
// return the leader's result, so the handler runs once per key at a time.
type idemFlight struct {
	done chan struct{}
	val  any
	err  error
}

// IdempotencyMiddleware replays the stored result of a call that carries an
// Idempotency-Key. A duplicate that arrives while the first call is still
// running waits for it (or for its own context) instead of running the handler
// again; that in-flight table lives in the middleware, not in a package global.
func IdempotencyMiddleware(store IdempotencyStore, ttl time.Duration) Middleware {
	var mu sync.Mutex
	inflight := make(map[string]*idemFlight)
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			if store == nil || call == nil || call.Headers == nil {
				return next(ctx, call, in)
			}
			key := strings.TrimSpace(call.Headers.Get("Idempotency-Key"))
			if key == "" {
				return next(ctx, call, in)
			}
			scoped := call.Name + ":" + key
			mu.Lock()
			if f, busy := inflight[scoped]; busy {
				mu.Unlock()
				select {
				case <-f.done:
					return f.val, f.err
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			f := &idemFlight{done: make(chan struct{})}
			inflight[scoped] = f
			mu.Unlock()

			finished := false
			defer func() {
				if !finished {
					// The handler panicked: duplicates must not see a silent success.
					f.err = errcode.New(errcode.RPCInternal, "idempotent call did not complete", nil)
				}
				mu.Lock()
				delete(inflight, scoped)
				mu.Unlock()
				close(f.done)
			}()
			if val, err, ok := store.Get(ctx, scoped); ok {
				f.val, f.err = val, err
				finished = true
				return val, err
			}
			val, err := next(ctx, call, in)
			if err == nil {
				_ = store.Set(ctx, scoped, val, nil, ttl)
			} else {
				var se *StatusError
				if errors.As(err, &se) && se != nil && se.Status >= 400 && se.Status < 500 && !idempotencyNeverCached(se.Status) {
					_ = store.Set(ctx, scoped, nil, err, ttl)
				}
			}
			f.val, f.err = val, err
			finished = true
			return val, err
		}
	}
}

// Ensure url import is used in server_native.go if needed (for query escaping helpers if shared).
var _ = url.Values{}
