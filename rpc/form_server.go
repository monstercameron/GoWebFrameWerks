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
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type formHandlerConfig struct {
	resolvedPeer   bool
	trustedOrigins []string
	redirectURL    string
	errorLogger    func(requestID string, err error)
	logger         *slog.Logger
	admission      func(context.Context, *http.Request) error
}

// WithFormAdmission adds an authorization check before form bodies are read.
// The callback runs once per HTTP form request after the existing method and
// cross-origin checks; returning an error rejects the request without parsing
// or spooling its body. Resource authorization based on decoded fields belongs
// in the action handler middleware, which runs after decoding.
func WithFormAdmission(fn func(context.Context, *http.Request) error) FormHandlerOption {
	return func(c *formHandlerConfig) { c.admission = fn }
}

// FormHandlerOption configures the plain HTML POST http.Handler returned by HandleForm.
type FormHandlerOption func(*formHandlerConfig)

// WithFormTrustedOrigins adds trusted cross-origin origins to the form
// handler's http.CrossOriginProtection CSRF guard.
func WithFormTrustedOrigins(origins ...string) FormHandlerOption {
	return func(c *formHandlerConfig) {
		c.trustedOrigins = append(c.trustedOrigins, origins...)
	}
}

// WithFormRedirectURL overrides the default safe same-origin redirect path used
// when a non-JSON HTML form POST succeeds.
func WithFormRedirectURL(target string) FormHandlerOption {
	return func(c *formHandlerConfig) {
		c.redirectURL = strings.TrimSpace(target)
	}
}

// WithFormErrorLogger overrides the logger used for unexpected internal errors
// during plain HTML form POST handling.
func WithFormErrorLogger(fn func(requestID string, err error)) FormHandlerOption {
	return func(c *formHandlerConfig) {
		c.errorLogger = fn
	}
}

// WithFormLogger attaches a structured *slog.Logger for form security and error events.
func WithFormLogger(l *slog.Logger) FormHandlerOption {
	return func(c *formHandlerConfig) {
		c.logger = l
	}
}

// sanitizeRedirectPath validates that target is a safe same-origin relative
// path starting with a single "/" and free of control chars, backslashes, or
// protocol-relative prefixes.
func sanitizeRedirectPath(target string) (string, bool) {
	s := strings.TrimSpace(target)
	if s == "" || s[0] != '/' {
		return "", false
	}
	if len(s) >= 2 && (s[1] == '/' || s[1] == '\\') {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < 0x20 || b == 0x7f || b == '\\' {
			return "", false
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "", false
	}
	return u.RequestURI(), true
}

func sameOriginRefererPath(referer, host string) (string, bool) {
	if referer == "" || host == "" {
		return "", false
	}
	u, err := url.Parse(referer)
	if err != nil {
		return "", false
	}
	if (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, host) {
		return "", false
	}
	return sanitizeRedirectPath(u.RequestURI())
}

// isPositiveAcceptQ reports whether an RFC 9110 §12.4.2 Accept quality value
// represents a positive weight (0 < q <= 1). Per RFC 9110, q=0 explicitly
// marks a media range as "not acceptable", and malformed weights are ignored.
func isPositiveAcceptQ(raw string) bool {
	if len(raw) == 0 {
		return false
	}
	switch raw[0] {
	case '1':
		if len(raw) == 1 {
			return true
		}
		if raw[1] != '.' {
			return false
		}
		for i := 2; i < len(raw); i++ {
			if raw[i] != '0' {
				return false
			}
		}
		return true
	case '0':
		if len(raw) == 1 || raw[1] != '.' {
			return false
		}
		nonZero := false
		for i := 2; i < len(raw); i++ {
			c := raw[i]
			if c < '0' || c > '9' {
				return false
			}
			if c != '0' {
				nonZero = true
			}
		}
		return nonZero
	default:
		return false
	}
}

func acceptsJSON(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, accept := range r.Header.Values("Accept") {
		if accept == "" {
			continue
		}
		for _, part := range strings.Split(accept, ",") {
			mediaType, params, err := mime.ParseMediaType(part)
			if err != nil {
				continue
			}
			if !strings.EqualFold(mediaType, "application/json") {
				continue
			}
			// Honor RFC 9110 §12.4.2 quality weights: omitted q defaults to 1,
			// while q=0 explicitly rejects JSON.
			if q, hasQ := params["q"]; hasQ && !isPositiveAcceptQ(q) {
				continue
			}
			return true
		}
	}
	return false
}

// HandleForm registers proc on reg as BOTH:
//  1. A normal typed JSON RPC Action procedure (serving POST /_fw/rpc/<name>
//     for post-hydration Wasm clients), AND
//  2. A plain HTML POST http.Handler (returned for mounting at proc.Endpoint)
//     that accepts application/x-www-form-urlencoded and multipart/form-data,
//     enforces same-origin/CSRF checks via http.CrossOriginProtection, decodes
//     fields via decode, runs fn through reg's Middleware chain, emits
//     X-FW-Revalidate headers, and either returns JSON (when Accept includes
//     application/json) or redirects with 303 See Other to a safe same-origin path.
func HandleForm[In, Out any](
	reg *Registry,
	proc FormProc[In, Out],
	decode func(values map[string][]string) (In, error),
	fn func(context.Context, In) (Out, error),
	opts ...FormHandlerOption,
) http.Handler {
	if reg == nil || decode == nil || fn == nil {
		panic(errcode.New(errcode.RPCUnregistered, "invalid rpc.HandleForm arguments", nil))
	}
	if !isValidProcName(proc.Name) {
		panic(errcode.New(errcode.RPCInvalidName, "invalid rpc form name: "+proc.Name, nil))
	}

	// Register the typed JSON RPC Action procedure on reg.
	action := Action[In, Out](reg, proc.Name, formActionOptions(proc)...)
	Handle(reg, action, fn)
	return newFormHandler(reg, action.meta(), proc, decode, opts)
}

func formActionOptions[In, Out any](proc FormProc[In, Out]) []ActionOption {
	var actionOpts []ActionOption
	if proc.codec != nil {
		actionOpts = append(actionOpts, WithCodec(proc.codec))
	}
	if proc.timeout > 0 {
		actionOpts = append(actionOpts, WithTimeout(proc.timeout))
	}
	if proc.maxBodyBytes > 0 {
		actionOpts = append(actionOpts, WithMaxBodyBytes(proc.maxBodyBytes))
	}
	return actionOpts
}

// newFormHandler builds the progressive form endpoint for the action m that is
// served from reg's middleware chain.
func newFormHandler[In, Out any](
	reg *Registry,
	m *procMeta,
	proc FormProc[In, Out],
	decode func(values map[string][]string) (In, error),
	opts []FormHandlerOption,
) http.Handler {
	cfg := formHandlerConfig{
		redirectURL: proc.redirectURL,
		errorLogger: func(requestID string, err error) {
			log.Printf("rpc form internal error request_id=%s err=%v", requestID, err)
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	cop := http.NewCrossOriginProtection()
	for _, origin := range cfg.trustedOrigins {
		if origin != "" {
			_ = cop.AddTrustedOrigin(origin)
		}
	}
	deny := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if cfg.logger != nil {
			securityLogger(cfg.logger, cfg.resolvedPeer, req).WarnContext(req.Context(), "rpc form security rejection",
				"event", "csrf_rejected",
				"code", string(errcode.RPCCSRF),
				"procedure", proc.Name,
				"origin", req.Header.Get("Origin"),
				"sec_fetch_site", req.Header.Get("Sec-Fetch-Site"),
				"request_id", requestIDFromRequest(req),
			)
		}
		if acceptsJSON(req) {
			writeJSONError(w, http.StatusForbidden, &StatusError{
				Status:  http.StatusForbidden,
				Code:    string(errcode.RPCCSRF),
				Message: "cross-origin request blocked",
			})
			return
		}
		http.Error(w, "cross-origin request blocked", http.StatusForbidden)
	})
	cop.SetDenyHandler(deny)

	maxBody := proc.maxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultMaxBodyBytes
	}
	maxMem := proc.maxMemory
	if maxMem <= 0 {
		maxMem = defaultMaxUploadMemory
	}

	multipartLimit := maxBody
	if proc.maxBodyBytes <= 0 {
		multipartLimit = defaultMaxUploadBytes
	}
	reg.mu.Lock()
	m.form = true
	m.formMultipart = multipartLimit
	m.maxUploadMemory = maxMem
	reg.mu.Unlock()

	core := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		reqID := requestIDFromRequest(req)
		wantJSON := acceptsJSON(req)

		writeErr := func(status int, se *StatusError) {
			if wantJSON {
				writeJSONError(w, status, se)
				return
			}
			http.Error(w, se.Message, status)
		}

		if req.Method != http.MethodPost {
			writeErr(http.StatusMethodNotAllowed, &StatusError{
				Status:  http.StatusMethodNotAllowed,
				Code:    string(errcode.RPCBadRequest),
				Message: "method not allowed",
			})
			return
		}
		if cfg.admission != nil {
			if err := cfg.admission(req.Context(), req); err != nil {
				status := admissionStatus(err)
				writeErr(status, &StatusError{Status: status, Code: "forbidden", Message: "form request denied"})
				return
			}
		}

		w.Header().Set("Cache-Control", "no-store")
		ct := req.Header.Get("Content-Type")
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil {
			writeErr(http.StatusUnsupportedMediaType, &StatusError{
				Status:  http.StatusUnsupportedMediaType,
				Code:    string(errcode.RPCBadRequest),
				Message: "Content-Type must be application/x-www-form-urlencoded or multipart/form-data",
			})
			return
		}

		var values map[string][]string
		switch mediaType {
		case "application/x-www-form-urlencoded":
			req.Body = http.MaxBytesReader(w, req.Body, maxBody)
			if err := req.ParseForm(); err != nil {
				var maxErr *http.MaxBytesError
				if errors.As(err, &maxErr) {
					writeErr(http.StatusRequestEntityTooLarge, &StatusError{
						Status:  http.StatusRequestEntityTooLarge,
						Code:    string(errcode.RPCTooLarge),
						Message: "form body exceeds limit",
					})
					return
				}
				writeErr(http.StatusBadRequest, &StatusError{
					Status:  http.StatusBadRequest,
					Code:    string(errcode.RPCBadRequest),
					Message: "malformed form body",
				})
				return
			}
			values = copyFormValues(req.PostForm)

		case "multipart/form-data":
			limit := maxBody
			if proc.maxBodyBytes <= 0 {
				limit = defaultMaxUploadBytes
			}
			req.Body = http.MaxBytesReader(w, req.Body, limit)
			mem := maxMem
			if limit < mem {
				mem = limit
			}
			if err := req.ParseMultipartForm(mem); err != nil {
				var maxErr *http.MaxBytesError
				if errors.As(err, &maxErr) {
					writeErr(http.StatusRequestEntityTooLarge, &StatusError{
						Status:  http.StatusRequestEntityTooLarge,
						Code:    string(errcode.RPCTooLarge),
						Message: "form body exceeds limit",
					})
					return
				}
				writeErr(http.StatusBadRequest, &StatusError{
					Status:  http.StatusBadRequest,
					Code:    string(errcode.RPCBadRequest),
					Message: "malformed multipart form body",
				})
				return
			}
			if req.MultipartForm != nil {
				defer func() { _ = req.MultipartForm.RemoveAll() }()
				values = copyFormValues(req.MultipartForm.Value)
			}

		default:
			writeErr(http.StatusUnsupportedMediaType, &StatusError{
				Status:  http.StatusUnsupportedMediaType,
				Code:    string(errcode.RPCBadRequest),
				Message: "Content-Type must be application/x-www-form-urlencoded or multipart/form-data",
			})
			return
		}

		in, err := decode(values)
		if err != nil {
			writeErr(http.StatusBadRequest, &StatusError{
				Status:  http.StatusBadRequest,
				Code:    string(errcode.RPCBadRequest),
				Message: err.Error(),
			})
			return
		}

		reg.mu.RLock()
		mws := make([]Middleware, 0, len(reg.middlewares))
		for _, raw := range reg.middlewares {
			if mw, ok := raw.(Middleware); ok {
				mws = append(mws, mw)
			}
		}
		reg.mu.RUnlock()

		call := &Call{
			Name:       m.name,
			Kind:       KindAction,
			IsSSR:      false,
			RequestID:  reqID,
			Headers:    req.Header.Clone(),
			RemoteAddr: req.RemoteAddr,
			ClientAddr: resolvedClientAddr(cfg.resolvedPeer, req),
		}

		hdrBuf := NewSSRHeaderBuffer()
		ctx := WithSSRHeaders(req.Context(), hdrBuf, req.Host)
		ctx = WithRevalidateCollector(ctx)
		ctx, cancel := context.WithTimeout(ctx, m.timeout)
		defer cancel()

		out, err := invokeWithMiddleware(ctx, call, in, m.handler.(HandlerFunc), mws)
		if err != nil {
			var se *StatusError
			if errors.As(err, &se) && se != nil {
				status := se.Status
				if status < 100 || status > 599 {
					status = http.StatusBadRequest
				}
				logStatusError(req.Context(), cfg.logger, se, status, m.name, reqID)
				writeErr(status, se)
				return
			}
			if errors.Is(err, context.DeadlineExceeded) {
				if wantJSON {
					writeSanitizedError(w, http.StatusGatewayTimeout, string(errcode.RPCTimeout), reqID)
				} else {
					http.Error(w, "request timed out", http.StatusGatewayTimeout)
				}
				return
			}
			logInternalRPCError(req.Context(), cfg.logger, m.name, reqID, err)
			if cfg.errorLogger != nil {
				cfg.errorLogger(reqID, err)
			}
			if wantJSON {
				writeSanitizedError(w, http.StatusInternalServerError, "internal_error", reqID)
			} else {
				http.Error(w, "internal server error", http.StatusInternalServerError)
			}
			return
		}

		hdrBuf.FlushTo(w.Header())
		if wantJSON {
			encodedOut, err := m.encode(out)
			if err != nil {
				logInternalRPCError(req.Context(), cfg.logger, m.name, reqID, err)
				if cfg.errorLogger != nil {
					cfg.errorLogger(reqID, err)
				}
				writeSanitizedError(w, http.StatusInternalServerError, "internal_error", reqID)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(encodedOut)
			return
		}

		target := "/"
		if rawRedir := firstFormValue(values, "_redirect"); rawRedir != "" {
			if safe, ok := sanitizeRedirectPath(rawRedir); ok {
				target = safe
			}
		} else if safe, ok := sanitizeRedirectPath(cfg.redirectURL); ok {
			target = safe
		} else if safe, ok := sameOriginRefererPath(req.Referer(), requestHost(cfg.resolvedPeer, req)); ok {
			target = safe
		}
		http.Redirect(w, req, target, http.StatusSeeOther)
	})

	if cfg.resolvedPeer {
		return resolvedPeerCSRF(cop, core, deny)
	}
	return cop.Handler(core)
}

func copyFormValues(src map[string][]string) map[string][]string {
	if len(src) == 0 {
		return map[string][]string{}
	}
	dst := make(map[string][]string, len(src))
	for k, vals := range src {
		cp := make([]string, len(vals))
		copy(cp, vals)
		dst[k] = cp
	}
	return dst
}

func firstFormValue(values map[string][]string, key string) string {
	vals := values[key]
	if len(vals) == 0 {
		return ""
	}
	return vals[0]
}
