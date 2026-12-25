//go:build !js || !wasm

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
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
		if v := sanitizeRequestID(req.Header.Get(HeaderFWRequestID)); v != "" {
			return v
		}
		if v := sanitizeRequestID(req.Header.Get(HeaderFWCorrelationID)); v != "" {
			return v
		}
	}
	return nextRequestID()
}

func rpcProcedureFromPath(path string) string {
	return rpcProcedureFromPathPrefix(path, DefaultRPCPrefix)
}

func rpcProcedureFromPathPrefix(path, prefix string) string {
	if prefix == "" {
		prefix = DefaultRPCPrefix
	}
	if !strings.HasPrefix(path, prefix) {
		if prefix == DefaultRPCPrefix {
			return strings.TrimPrefix(path, "/")
		}
		return ""
	}
	return strings.TrimPrefix(path[len(prefix):], "/")
}

func appendVary(h http.Header, tokens ...string) {
	existing := h.Values("Vary")
	has := func(tok string) bool {
		for _, line := range existing {
			for _, part := range strings.Split(line, ",") {
				if strings.EqualFold(strings.TrimSpace(part), tok) {
					return true
				}
			}
		}
		return false
	}
	for _, tok := range tokens {
		if tok != "" && !has(tok) {
			h.Add("Vary", tok)
			existing = append(existing, tok)
		}
	}
}

func writeTrustedCORSHeaders(w http.ResponseWriter, req *http.Request, trustedSet map[string]struct{}) bool {
	if len(trustedSet) == 0 {
		return false
	}
	appendVary(w.Header(), "Origin")
	origin := req.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if _, ok := trustedSet[origin]; !ok {
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Expose-Headers", exposedCORSHeadersValue)
	w.Header().Set("Access-Control-Allow-Credentials", "true")
	return true
}

func handleCORSPreflight(w http.ResponseWriter, req *http.Request, trustedSet map[string]struct{}, allowMethods string) bool {
	if req.Method != http.MethodOptions || len(trustedSet) == 0 {
		return false
	}
	appendVary(w.Header(), "Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers")
	origin := req.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if _, ok := trustedSet[origin]; !ok {
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Allow-Methods", allowMethods)
	w.Header().Set("Access-Control-Allow-Headers", allowedCORSHeadersValue)
	w.Header().Set("Access-Control-Expose-Headers", exposedCORSHeadersValue)
	w.Header().Set("Access-Control-Allow-Credentials", "true")
	w.Header().Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
	return true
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
