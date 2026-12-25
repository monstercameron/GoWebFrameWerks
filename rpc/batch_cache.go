//go:build !js || !wasm

package rpc

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	defaultMaxBatchSize    = 20
	defaultMaxBatchBody    = 4 << 20 // 4 MiB
	defaultServerCacheTTL  = 30 * time.Second
	defaultServerCacheSize = 1000
)

// BatchRequest represents one procedure call inside an RPC batch request array.
type BatchRequest struct {
	ID        string          `json:"id"`
	Procedure string          `json:"procedure"`
	Input     json.RawMessage `json:"input"`
}

// BatchResponse represents the individual outcome of a BatchRequest.
type BatchResponse struct {
	ID     string          `json:"id"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// BatchOptions configures BatchHandler.
type BatchOptions struct {
	// MaxBatchSize caps the number of sub-requests allowed in a single batch (default 20).
	MaxBatchSize int
	// MaxBodyBytes caps the aggregate HTTP request body size for a batch (default 4 MiB).
	MaxBodyBytes int64
	// HandlerOptions are forwarded to reg.HTTPHandler when building the inner RPC handler.
	HandlerOptions []HTTPHandlerOption
}

type batchResponseRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newBatchResponseRecorder() *batchResponseRecorder {
	return &batchResponseRecorder{
		header: make(http.Header),
		status: http.StatusOK,
	}
}

func (rec *batchResponseRecorder) Header() http.Header {
	return rec.header
}

func (rec *batchResponseRecorder) WriteHeader(code int) {
	rec.status = code
}

func (rec *batchResponseRecorder) Write(p []byte) (int, error) {
	return rec.body.Write(p)
}

// BatchHandler returns an http.Handler that executes a JSON array of
// BatchRequest entries in a single HTTP round trip by dispatching each
// sub-request through reg.HTTPHandler, preserving CSRF checks, cookies,
// headers, and registered RPC middleware.
func BatchHandler(reg *Registry, opts BatchOptions) http.Handler {
	inner := reg.HTTPHandler(opts.HandlerOptions...)

	maxBatch := opts.MaxBatchSize
	if maxBatch <= 0 {
		maxBatch = defaultMaxBatchSize
	}
	maxBody := opts.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultMaxBatchBody
	}

	// Mirror CrossOriginProtection on the outer batch endpoint so cross-origin
	// POSTs are rejected even for empty or malformed batch payloads.
	var cfg httpHandlerConfig
	for _, opt := range opts.HandlerOptions {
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
	prefix := normalizeRPCPrefix(cfg.pathPrefix)
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if len(trustedSet) > 0 {
			appendVary(w.Header(), "Origin")
		}
		writeJSONError(w, http.StatusForbidden, &StatusError{
			Status:  http.StatusForbidden,
			Code:    string(errcode.RPCCSRF),
			Message: "cross-origin request blocked",
		})
	}))

	core := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleCORSPreflight(w, r, trustedSet, "POST, OPTIONS") {
			return
		}
		writeTrustedCORSHeaders(w, r, trustedSet)
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, &StatusError{
				Status:  http.StatusMethodNotAllowed,
				Code:    string(errcode.RPCBadRequest),
				Message: "method not allowed",
			})
			return
		}

		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			writeJSONError(w, http.StatusUnsupportedMediaType, &StatusError{
				Status:  http.StatusUnsupportedMediaType,
				Code:    string(errcode.RPCBadRequest),
				Message: "Content-Type must be application/json",
			})
			return
		}

		limited := http.MaxBytesReader(w, r.Body, maxBody)
		rawBody, err := readBodyWithHint(limited, r.ContentLength, maxBody)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeJSONError(w, http.StatusRequestEntityTooLarge, &StatusError{
					Status:  http.StatusRequestEntityTooLarge,
					Code:    string(errcode.RPCTooLarge),
					Message: "batch request body exceeds limit",
				})
				return
			}
			writeJSONError(w, http.StatusBadRequest, &StatusError{
				Status:  http.StatusBadRequest,
				Code:    string(errcode.RPCBadRequest),
				Message: "failed to read batch request body",
			})
			return
		}

		var reqs []BatchRequest
		if err := json.Unmarshal(rawBody, &reqs); err != nil {
			writeJSONError(w, http.StatusBadRequest, &StatusError{
				Status:  http.StatusBadRequest,
				Code:    string(errcode.RPCBadRequest),
				Message: "malformed batch request payload",
			})
			return
		}

		if len(reqs) > maxBatch {
			writeJSONError(w, http.StatusBadRequest, &StatusError{
				Status:  http.StatusBadRequest,
				Code:    string(errcode.RPCBadRequest),
				Message: "batch size exceeds limit",
			})
			return
		}

		responses := make([]BatchResponse, 0, len(reqs))
		for _, item := range reqs {
			if !isValidProcName(item.Procedure) {
				responses = append(responses, BatchResponse{
					ID:     item.ID,
					Status: http.StatusNotFound,
					Error:  "rpc procedure not found",
				})
				continue
			}
			// Streams and uploads need a live connection or a multipart body; run
			// through the in-memory recorder they would hold the whole batch open.
			if !batchKindAllowed(reg, item.Procedure) {
				responses = append(responses, BatchResponse{
					ID:     item.ID,
					Status: http.StatusBadRequest,
					Error:  "rpc procedure kind cannot run in a batch",
				})
				continue
			}

			subBody := []byte(item.Input)
			subReq := r.Clone(r.Context())
			subReq.Method = http.MethodPost
			subReq.URL = &url.URL{Path: prefix + item.Procedure}
			subReq.RequestURI = subReq.URL.Path
			subReq.Body = io.NopCloser(bytes.NewReader(subBody))
			subReq.ContentLength = int64(len(subBody))
			subReq.Header = r.Header.Clone()
			subReq.Header.Set("Content-Type", "application/json")
			subReq.Header.Del("Content-Length")

			rec := newBatchResponseRecorder()
			inner.ServeHTTP(rec, subReq)

			for _, sc := range rec.Header().Values("Set-Cookie") {
				w.Header().Add("Set-Cookie", sc)
			}

			trimmed := bytes.TrimSpace(rec.body.Bytes())
			br := BatchResponse{
				ID:     item.ID,
				Status: rec.status,
			}
			if rec.status >= 200 && rec.status < 300 {
				if len(trimmed) > 0 && json.Valid(trimmed) {
					br.Body = json.RawMessage(append([]byte(nil), trimmed...))
				}
			} else {
				if len(trimmed) > 0 && json.Valid(trimmed) {
					br.Body = json.RawMessage(append([]byte(nil), trimmed...))
				}
				var se StatusError
				if len(trimmed) > 0 && json.Unmarshal(trimmed, &se) == nil && (se.Message != "" || se.Code != "") {
					br.Error = se.Error()
				} else if len(trimmed) > 0 {
					br.Error = string(trimmed)
				} else {
					br.Error = http.StatusText(rec.status)
				}
			}
			responses = append(responses, br)
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(responses)
	})

	return cop.Handler(core)
}

// ServerCacheConfig configures an in-memory server-side RPC response cache.
//
// Security: By default, requests carrying a Cookie or Authorization header
// bypass the cache completely (neither read from nor stored in the cache) to
// prevent cross-user data leaks when the default key only includes procedure
// name and input. To cache authenticated RPC responses, callers MUST set
// AllowAuthenticated: true AND provide a custom KeyFunc that incorporates the
// authenticated caller identity (for example, a verified user or session ID
// from ctx) into every returned cache key. When KeyFunc is nil, authenticated
// requests always bypass the cache even if AllowAuthenticated is true.
type ServerCacheConfig struct {
	// TTL is the duration cached entries remain valid (default 30s).
	TTL time.Duration
	// MaxEntries bounds the cache size using LRU eviction (default 1000).
	MaxEntries int
	// KeyFunc derives a cache key for a procedure call. Returning (_, false) skips
	// caching for that invocation. When nil, only unauthenticated KindQuery calls
	// are cached using "<proc>:<json(input)>".
	//
	// Security: Any KeyFunc used with AllowAuthenticated: true MUST include the
	// caller's identity (e.g. session/user ID) in the cache key so private
	// responses are never served to another user or anonymous caller.
	KeyFunc func(ctx context.Context, proc string, input any) (string, bool)
	// AllowAuthenticated permits caching calls whose incoming request carries a
	// Cookie or Authorization header, provided a custom KeyFunc is also configured.
	// When false (the default), or when KeyFunc is nil, authenticated requests
	// bypass the cache completely.
	AllowAuthenticated bool
}

type serverCacheEntry struct {
	key       string
	val       any
	expiresAt time.Time
}

// ServerCache provides a bounded, TTL-based, thread-safe server-side RPC
// response cache exposed as an rpc.Middleware.
type ServerCache struct {
	mu                 sync.Mutex
	ttl                time.Duration
	maxEntries         int
	keyFunc            func(ctx context.Context, proc string, input any) (string, bool)
	customKeyFn        bool
	allowAuthenticated bool
	now                func() time.Time
	entries            map[string]*list.Element
	lru                *list.List
}

// NewServerCache constructs a ServerCache from cfg.
func NewServerCache(cfg ServerCacheConfig) *ServerCache {
	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = defaultServerCacheTTL
	}
	maxEntries := cfg.MaxEntries
	if maxEntries <= 0 {
		maxEntries = defaultServerCacheSize
	}
	keyFn := cfg.KeyFunc
	custom := keyFn != nil
	if keyFn == nil {
		keyFn = defaultServerCacheKey
	}
	return &ServerCache{
		ttl:                ttl,
		maxEntries:         maxEntries,
		keyFunc:            keyFn,
		customKeyFn:        custom,
		allowAuthenticated: cfg.AllowAuthenticated,
		now:                time.Now,
		entries:            make(map[string]*list.Element),
		lru:                list.New(),
	}
}

func callHasAuthHeaders(call *Call) bool {
	if call == nil || len(call.Headers) == 0 {
		return false
	}
	return len(call.Headers.Values("Cookie")) > 0 || len(call.Headers.Values("Authorization")) > 0
}

func defaultServerCacheKey(_ context.Context, proc string, input any) (string, bool) {
	if proc == "" {
		return "", false
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return "", false
	}
	return proc + ":" + string(raw), true
}

func (c *ServerCache) get(key string) (any, bool) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()

	elem, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	entry := elem.Value.(*serverCacheEntry)
	if !now.Before(entry.expiresAt) {
		delete(c.entries, key)
		c.lru.Remove(elem)
		return nil, false
	}
	c.lru.MoveToFront(elem)
	return entry.val, true
}

func (c *ServerCache) set(key string, val any) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()

	if elem, ok := c.entries[key]; ok {
		entry := elem.Value.(*serverCacheEntry)
		entry.val = val
		entry.expiresAt = now.Add(c.ttl)
		c.lru.MoveToFront(elem)
		return
	}

	for len(c.entries) >= c.maxEntries && c.lru.Len() > 0 {
		back := c.lru.Back()
		stale := back.Value.(*serverCacheEntry)
		delete(c.entries, stale.key)
		c.lru.Remove(back)
	}

	entry := &serverCacheEntry{
		key:       key,
		val:       val,
		expiresAt: now.Add(c.ttl),
	}
	elem := c.lru.PushFront(entry)
	c.entries[key] = elem
}

// Invalidate removes a single key from the cache.
func (c *ServerCache) Invalidate(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		delete(c.entries, key)
		c.lru.Remove(elem)
	}
}

// Clear removes all entries from the cache.
func (c *ServerCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
	c.lru.Init()
}

// Len returns the number of entries currently stored in the cache.
func (c *ServerCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Middleware returns an rpc.Middleware that serves cached responses for hits
// and caches successful executions for cfg.TTL. Requests carrying Cookie or
// Authorization headers bypass the cache unless both a custom KeyFunc and
// AllowAuthenticated: true are configured.
func (c *ServerCache) Middleware() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(ctx context.Context, call *Call, in any) (any, error) {
			if c == nil || call == nil || call.Kind == KindStream {
				return next(ctx, call, in)
			}
			if !c.customKeyFn && call.Kind != KindQuery {
				return next(ctx, call, in)
			}
			if callHasAuthHeaders(call) && (!c.customKeyFn || !c.allowAuthenticated) {
				return next(ctx, call, in)
			}
			key, ok := c.keyFunc(ctx, call.Name, in)
			if !ok || key == "" {
				return next(ctx, call, in)
			}
			if val, hit := c.get(key); hit {
				return val, nil
			}
			out, err := next(ctx, call, in)
			if err == nil {
				c.set(key, out)
			}
			return out, err
		}
	}
}

// batchKindAllowed reports whether name is a registered Query or Action. Stream
// and upload procedures are refused inside a batch; an unknown name is allowed
// through so the inner handler reports it as before.
func batchKindAllowed(reg *Registry, name string) bool {
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	m, ok := reg.procs[name]
	return !ok || (m.kind != KindStream && m.kind != KindUpload)
}
