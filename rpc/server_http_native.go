//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type httpHandlerConfig struct {
	resolvedPeer       bool
	trustedOrigins     []string
	pathPrefix         string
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

// WithTrustedOrigins adds exact trusted cross-origin origins (scheme://host[:port])
// to http.CrossOriginProtection and enables CORS handling for those origins on
// Registry.HTTPHandler and BatchHandler: OPTIONS preflight requests receive
// 204 No Content with Access-Control-Allow-Origin, Access-Control-Allow-Methods,
// Access-Control-Allow-Headers (from AllowedCORSHeaders),
// Access-Control-Expose-Headers (from ExposedCORSHeaders),
// Access-Control-Allow-Credentials: true, and Vary; non-preflight responses
// carry the matching Allow-Origin, Expose-Headers, Allow-Credentials, and
// Vary: Origin headers. Untrusted origins never receive CORS headers and are
// rejected on state-changing requests (403) and preflights (405).
//
// Note: app.App's built-in HTTP server continues to set
// Cross-Origin-Resource-Policy: same-origin on /_fw/rpc/* responses; mount
// Registry.HTTPHandler directly on your own mux when serving a separate browser
// origin.
func WithTrustedOrigins(origins ...string) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		c.trustedOrigins = append(c.trustedOrigins, origins...)
	}
}

// WithPathPrefix configures the URL path prefix served by Registry.HTTPHandler
// and expected on sub-requests dispatched by BatchHandler (default
// DefaultRPCPrefix, "/_fw/rpc/"). Requests outside a custom prefix receive 404.
func WithPathPrefix(prefix string) HTTPHandlerOption {
	return func(c *httpHandlerConfig) {
		c.pathPrefix = normalizeRPCPrefix(prefix)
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
// The deadline covers one event being written and is lifted when the event is
// out, so a stream may stay silent for any length of time.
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

// HTTPHandler returns an http.Handler serving /_fw/rpc/<name> (or the prefix
// configured via WithPathPrefix) for all registered procedures. It validates
// handler completeness at startup.
func (r *Registry) HTTPHandler(opts ...HTTPHandlerOption) http.Handler {
	r.ValidateCompleteness()

	cfg := httpHandlerConfig{
		pathPrefix:         DefaultRPCPrefix,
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
	prefix := normalizeRPCPrefix(cfg.pathPrefix)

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
		if len(trustedSet) > 0 {
			appendVary(w.Header(), "Origin")
		}
		if cfg.buildID != "" {
			w.Header().Set(HeaderFWBuild, cfg.buildID)
		}
		if cfg.logger != nil {
			reqID := requestIDFromRequest(req)
			securityLogger(cfg.logger, cfg.resolvedPeer, req).WarnContext(req.Context(), "rpc security rejection",
				"event", "csrf_rejected",
				"code", string(errcode.RPCCSRF),
				"procedure", rpcProcedureFromPathPrefix(req.URL.Path, prefix),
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
			w.Header().Set(HeaderFWBuild, cfg.buildID)
		}
		if handleCORSPreflight(w, req, trustedSet, "GET, POST, OPTIONS") {
			return
		}
		writeTrustedCORSHeaders(w, req, trustedSet)

		name := rpcProcedureFromPathPrefix(req.URL.Path, prefix)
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
			rawBody, err = readBodyWithHint(limited, req.ContentLength, m.maxBodyBytes)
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
