package rpc

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	defaultMaxBodyBytes   int64         = 1 << 20  // 1 MiB
	defaultMaxUploadBytes int64         = 10 << 20 // 10 MiB
	defaultTimeout        time.Duration = 30 * time.Second
	defaultMaxGETBytes    int           = 1536
	defaultCacheTTL       time.Duration = 5 * time.Minute
	maxJSONDepth          int           = 64
)

// Registrar provides access to an underlying *Registry. It is implemented by
// *Registry and *app.App (!wasm) to keep rpc acyclic.
type Registrar interface {
	RPCRegistry() *Registry
}

// Procedure is the sealed interface implemented by QueryDef and ActionDef.
type Procedure[In, Out any] interface {
	procedure()
	Name() string
	meta() *procMeta
}

// Codec is an alias for rx.Codec used to encode/decode RPC inputs and outputs.
type Codec = rx.Codec

type jsonCodec struct{}

func (jsonCodec) Marshal(v any) ([]byte, error)        { return marshalJSON(v) }
func (jsonCodec) Unmarshal(data []byte, dst any) error { return unmarshalJSON(data, dst) }

var defaultCodec Codec = jsonCodec{}

// JSONCodec returns the codec RPC uses for its JSON wire format. Pass it to
// app.WithBootCodec so the browser decodes route-loader data that the server
// serialised into __fw_boot. A Registry supplies it by default, so an app
// that uses WithRPC needs no explicit boot codec.
func JSONCodec() Codec { return jsonCodec{} }

// ProcedureKind identifies whether a registered procedure is a Query, Action, Stream, or Upload.
type ProcedureKind uint8

const (
	// KindQuery is a read-only procedure.
	KindQuery ProcedureKind = iota
	// KindAction is a mutating procedure.
	KindAction
	// KindStream is a server-streaming procedure.
	KindStream
	// KindUpload is an upload procedure.
	KindUpload
)

type procConfig struct {
	allowGET            bool
	maxGETBytes         int
	publicCacheable     bool
	staleTime           time.Duration
	cacheTTL            time.Duration
	hasCacheTTL         bool
	swr                 bool
	retryMaxAttempts    int
	retryBaseDelay      time.Duration
	noDedup             bool
	codec               Codec
	timeout             time.Duration
	maxBodyBytes        int64
	tags                []string
	uploadField         string
	allowedContentTypes []string
	maxUploadMemory     int64
}

type procMeta struct {
	name                string
	kind                ProcedureKind
	reg                 *Registry
	allowGET            bool
	maxGETBytes         int
	publicCacheable     bool
	staleTime           time.Duration
	cacheTTL            time.Duration
	swr                 bool
	retryMaxAttempts    int
	retryBaseDelay      time.Duration
	noDedup             bool
	codec               Codec
	timeout             time.Duration
	maxBodyBytes        int64
	tags                []string
	uploadField         string
	allowedContentTypes []string
	maxUploadMemory     int64

	// Form descriptor state, set by HandleForm under reg.mu.
	form          bool
	formMultipart int64

	// Server-side handler state (populated by server_native.go).
	handler       any
	decode        func([]byte) (any, error)
	encode        func(any) ([]byte, error)
	stream        func(context.Context, any, any) error
	streamFactory any
}

// QueryOption configures a QueryDef.
type QueryOption interface {
	queryOption(*procConfig)
}

// ActionOption configures an ActionDef.
type ActionOption interface {
	actionOption(*procConfig)
}

// StreamOption configures a StreamDef.
type StreamOption interface {
	streamOption(*procConfig)
}

type queryOptFn func(*procConfig)

func (f queryOptFn) queryOption(c *procConfig) { f(c) }

type commonOptFn func(*procConfig)

func (f commonOptFn) queryOption(c *procConfig)  { f(c) }
func (f commonOptFn) actionOption(c *procConfig) { f(c) }
func (f commonOptFn) streamOption(c *procConfig) { f(c) }
func (f commonOptFn) uploadOption(c *procConfig) { f(c) }

// AllowGET enables GET /_fw/rpc/<name> requests for an idempotent Query.
func AllowGET() QueryOption {
	return queryOptFn(func(c *procConfig) {
		c.allowGET = true
		if c.maxGETBytes <= 0 {
			c.maxGETBytes = defaultMaxGETBytes
		}
	})
}

// MaxGETBytes sets the maximum query string byte length allowed for GET queries.
func MaxGETBytes(n int) QueryOption {
	return queryOptFn(func(c *procConfig) {
		if n > 0 {
			c.maxGETBytes = n
		}
	})
}

// PublicCacheable allows GET query responses to use public Cache-Control instead of private.
func PublicCacheable() QueryOption {
	return queryOptFn(func(c *procConfig) { c.publicCacheable = true })
}

// WithStaleTime sets how long a cached query result is considered fresh.
func WithStaleTime(d time.Duration) QueryOption {
	return queryOptFn(func(c *procConfig) {
		if d >= 0 {
			c.staleTime = d
		}
	})
}

// WithCacheTTL sets how long an unused cached query result is retained (default 5m).
func WithCacheTTL(d time.Duration) QueryOption {
	return queryOptFn(func(c *procConfig) {
		if d >= 0 {
			c.cacheTTL = d
			c.hasCacheTTL = true
		}
	})
}

// WithSWR enables stale-while-revalidate caching for a Query.
func WithSWR(staleTime, maxAge time.Duration) QueryOption {
	return queryOptFn(func(c *procConfig) {
		if staleTime >= 0 {
			c.staleTime = staleTime
		}
		if maxAge >= 0 {
			c.cacheTTL = maxAge
			c.hasCacheTTL = true
		}
		c.swr = true
	})
}

// WithRetry configures exponential-backoff with jitter retries on transient
// errors (network, 429, 5xx) for an idempotent Query.
func WithRetry(maxAttempts int, baseDelay time.Duration) QueryOption {
	return queryOptFn(func(c *procConfig) {
		if maxAttempts > 0 {
			c.retryMaxAttempts = maxAttempts
		}
		if baseDelay > 0 {
			c.retryBaseDelay = baseDelay
		}
	})
}

// WithNoDedup disables in-flight request deduplication for a Query.
func WithNoDedup() QueryOption {
	return queryOptFn(func(c *procConfig) { c.noDedup = true })
}

// WithCodec overrides the default JSON codec for a procedure.
func WithCodec(c Codec) commonOptFn {
	return commonOptFn(func(cfg *procConfig) { cfg.codec = c })
}

// WithTimeout overrides the default 30s server execution timeout for a procedure.
func WithTimeout(d time.Duration) commonOptFn {
	return commonOptFn(func(cfg *procConfig) {
		if d > 0 {
			cfg.timeout = d
		}
	})
}

// WithMaxBodyBytes overrides the default 1 MiB request body limit for a procedure.
func WithMaxBodyBytes(n int64) commonOptFn {
	return commonOptFn(func(cfg *procConfig) {
		if n > 0 {
			cfg.maxBodyBytes = n
		}
	})
}

// Registry holds all declared RPC procedure contracts and, on native servers,
// their registered handlers and middleware chain.
type Registry struct {
	mu          sync.RWMutex
	procs       map[string]*procMeta
	order       []string
	middlewares []any // stores Middleware on !wasm without importing net/http here
}

// NewRegistry creates an empty RPC contract registry.
func NewRegistry() *Registry {
	return &Registry{
		procs: make(map[string]*procMeta),
	}
}

// RPCRegistry implements Registrar.
func (r *Registry) RPCRegistry() *Registry {
	return r
}

// BootCodec returns the codec app uses by default to decode __fw_boot route
// data when WithRPC is set and WithBootCodec is not. It is JSONCodec, which
// matches the server's JSON boot payload.
func (r *Registry) BootCodec() Codec { return JSONCodec() }

// RPCNames returns the registered procedure names in deterministic declaration order.
// It satisfies app.RPCProvider structurally so app (js/wasm) stays zero-reflect
// when rpc is unimported.
func (r *Registry) RPCNames() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, len(r.order))
	copy(out, r.order)
	return out
}

func isValidProcName(name string) bool {
	if len(name) < 1 || len(name) > 128 {
		return false
	}
	b0 := name[0]
	if !((b0 >= 'a' && b0 <= 'z') || (b0 >= 'A' && b0 <= 'Z') || (b0 >= '0' && b0 <= '9')) {
		return false
	}
	for i := 1; i < len(name); i++ {
		b := name[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '.' || b == '_' || b == '-' {
			continue
		}
		return false
	}
	return true
}

func (r *Registry) register(name string, kind ProcedureKind, cfg procConfig) *procMeta {
	if r == nil {
		panic(errcode.New(errcode.RPCUnregistered, "rpc registry is nil", nil))
	}
	if !isValidProcName(name) {
		panic(errcode.New(errcode.RPCInvalidName, "invalid rpc procedure name: "+name, nil))
	}

	codec := cfg.codec
	if codec == nil {
		codec = defaultCodec
	}
	timeout := cfg.timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxBody := cfg.maxBodyBytes
	if maxBody <= 0 {
		if kind == KindUpload {
			maxBody = defaultMaxUploadBytes
		} else {
			maxBody = defaultMaxBodyBytes
		}
	}
	cacheTTL := defaultCacheTTL
	if cfg.hasCacheTTL {
		cacheTTL = cfg.cacheTTL
	}
	maxGET := cfg.maxGETBytes
	if cfg.allowGET && maxGET <= 0 {
		maxGET = defaultMaxGETBytes
	}

	tags := dedupNonEmptyStrings(cfg.tags)
	allowedCTs := dedupNonEmptyStrings(cfg.allowedContentTypes)

	m := &procMeta{
		name:                name,
		kind:                kind,
		reg:                 r,
		allowGET:            cfg.allowGET,
		maxGETBytes:         maxGET,
		publicCacheable:     cfg.publicCacheable,
		staleTime:           cfg.staleTime,
		cacheTTL:            cacheTTL,
		swr:                 cfg.swr,
		retryMaxAttempts:    cfg.retryMaxAttempts,
		retryBaseDelay:      cfg.retryBaseDelay,
		noDedup:             cfg.noDedup,
		codec:               codec,
		timeout:             timeout,
		maxBodyBytes:        maxBody,
		tags:                tags,
		uploadField:         cfg.uploadField,
		allowedContentTypes: allowedCTs,
		maxUploadMemory:     cfg.maxUploadMemory,
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.procs == nil {
		r.procs = make(map[string]*procMeta)
	}
	if _, exists := r.procs[name]; exists {
		panic(errcode.New(errcode.RPCDupName, "duplicate rpc procedure name: "+name, nil))
	}
	r.procs[name] = m
	r.order = append(r.order, name)
	return m
}

// QueryDef is a typed read-only RPC query contract.
type QueryDef[In, Out any] struct {
	m *procMeta
}

func (q *QueryDef[In, Out]) procedure() {}

// Name returns the query procedure name.
func (q *QueryDef[In, Out]) Name() string    { return q.m.name }
func (q *QueryDef[In, Out]) meta() *procMeta { return q.m }

// Query registers a typed QueryDef on reg.
func Query[In, Out any](reg *Registry, name string, opts ...QueryOption) *QueryDef[In, Out] {
	var cfg procConfig
	for _, opt := range opts {
		if opt != nil {
			opt.queryOption(&cfg)
		}
	}
	m := reg.register(name, KindQuery, cfg)
	return &QueryDef[In, Out]{m: m}
}

// ActionDef is a typed mutating RPC action contract.
type ActionDef[In, Out any] struct {
	m *procMeta
}

func (a *ActionDef[In, Out]) procedure() {}

// Name returns the action procedure name.
func (a *ActionDef[In, Out]) Name() string    { return a.m.name }
func (a *ActionDef[In, Out]) meta() *procMeta { return a.m }

// Action registers a typed ActionDef on reg.
func Action[In, Out any](reg *Registry, name string, opts ...ActionOption) *ActionDef[In, Out] {
	var cfg procConfig
	for _, opt := range opts {
		if opt != nil {
			opt.actionOption(&cfg)
		}
	}
	m := reg.register(name, KindAction, cfg)
	return &ActionDef[In, Out]{m: m}
}

// StreamDef is a typed server-sent event stream RPC contract.
type StreamDef[In, Out any] struct {
	m *procMeta
}

// Name returns the stream procedure name.
func (s *StreamDef[In, Out]) Name() string    { return s.m.name }
func (s *StreamDef[In, Out]) meta() *procMeta { return s.m }

// Stream registers a typed StreamDef on reg.
func Stream[In, Out any](reg *Registry, name string, opts ...StreamOption) *StreamDef[In, Out] {
	var cfg procConfig
	for _, opt := range opts {
		if opt != nil {
			opt.streamOption(&cfg)
		}
	}
	m := reg.register(name, KindStream, cfg)
	return &StreamDef[In, Out]{m: m}
}

// TransportFunc is a pluggable RPC transport hook for testing and custom clients.
type TransportFunc func(ctx context.Context, procName string, kind ProcedureKind, codec Codec, in any, outPtr any) error

type transportKey struct{}

// WithTransport attaches a custom TransportFunc to ctx (used by testkit mocks).
func WithTransport(ctx context.Context, fn TransportFunc) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, transportKey{}, fn)
}

func transportFromContext(ctx context.Context) (TransportFunc, bool) {
	if ctx == nil {
		return nil, false
	}
	fn, ok := ctx.Value(transportKey{}).(TransportFunc)
	return fn, ok && fn != nil
}

type ssrDispatchFunc func(ctx context.Context, m *procMeta, in any) (any, error)
type ssrDispatchKey struct{}
type ssrModeKey struct{}

// IsSSR reports whether ctx is executing inside an SSR render.
func IsSSR(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(ssrModeKey{}).(bool)
	return v
}

func ssrDispatcherFromContext(ctx context.Context) (ssrDispatchFunc, bool) {
	if ctx == nil {
		return nil, false
	}
	fn, ok := ctx.Value(ssrDispatchKey{}).(ssrDispatchFunc)
	return fn, ok && fn != nil
}

// Call executes the query, using the per-runtime QueryCache (dedup, SWR) and
// retry policy when configured.
func (q *QueryDef[In, Out]) Call(ctx context.Context, in In) (Out, error) {
	var zero Out
	if ctx == nil {
		ctx = context.Background()
	}
	rawIn, err := q.m.codec.Marshal(in)
	if err != nil {
		return zero, errcode.New(errcode.RPCBadRequest, "failed to encode query input", err)
	}

	fetcher := func(fctx context.Context) (any, error) {
		return q.fetchWithRetry(fctx, in, rawIn)
	}

	cache, hasCache := QueryCacheFromContext(ctx)
	if hasCache && len(q.m.tags) > 0 {
		cache.registerProcTags(q.m.name, q.m.tags)
	}
	if !hasCache || q.m.noDedup && q.m.staleTime == 0 && !q.m.swr {
		v, err := fetcher(ctx)
		if err != nil {
			return zero, err
		}
		if v == nil {
			return zero, nil
		}
		return v.(Out), nil
	}

	v, err := cache.getOrFetch(ctx, q.m, string(rawIn), fetcher)
	if err != nil {
		return zero, err
	}
	if v == nil {
		return zero, nil
	}
	return v.(Out), nil
}

const maxRetryDelay = 30 * time.Second

func retryBackoffDelay(baseDelay time.Duration, attempt int) time.Duration {
	if baseDelay <= 0 {
		baseDelay = 50 * time.Millisecond
	}
	shift := min(attempt-1, 30)
	if shift < 0 {
		shift = 0
	}
	if baseDelay > maxRetryDelay>>uint(shift) {
		return maxRetryDelay
	}
	delay := baseDelay << uint(shift)
	if delay <= 0 || delay > maxRetryDelay {
		delay = maxRetryDelay
	}
	return delay
}

func (q *QueryDef[In, Out]) fetchWithRetry(ctx context.Context, in In, rawIn []byte) (Out, error) {
	var zero Out
	attempts := q.m.retryMaxAttempts
	if attempts < 1 {
		attempts = 1
	}
	baseDelay := q.m.retryBaseDelay
	if baseDelay <= 0 {
		baseDelay = 50 * time.Millisecond
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			delay := retryBackoffDelay(baseDelay, attempt)
			// Add up to 25% jitter to prevent thundering herds.
			jitter := time.Duration(rand.Int64N(int64(delay/4) + 1))
			timer := time.NewTimer(delay + jitter)
			select {
			case <-ctx.Done():
				timer.Stop()
				return zero, ctx.Err()
			case <-timer.C:
			}
		}

		out, err := q.executeOnce(ctx, in, rawIn)
		if err == nil {
			return out, nil
		}
		lastErr = err
		if !isRetryableError(err) || ctx.Err() != nil {
			return zero, err
		}
	}
	return zero, lastErr
}

func isRetryableError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var se *StatusError
	if errors.As(err, &se) && se != nil {
		return se.Status == 429 || se.Status >= 500
	}
	var ce *errcode.Error
	if errors.As(err, &ce) && ce != nil {
		switch ce.Code {
		case errcode.RPCBadRequest, errcode.RPCCSRF, errcode.RPCTooLarge, errcode.RPCActionInSSR:
			return false
		}
	}
	return true
}

func (q *QueryDef[In, Out]) executeOnce(ctx context.Context, in In, rawIn []byte) (Out, error) {
	var zero Out
	if fn, ok := transportFromContext(ctx); ok {
		var startMs float64
		if devhook.Enabled {
			startMs = devhook.NowMs()
		}
		var out Out
		err := fn(ctx, q.m.name, KindQuery, q.m.codec, in, &out)
		if devhook.Enabled {
			method := "POST"
			if q.m.allowGET && len(rawIn) <= q.m.maxGETBytes {
				method = "GET"
			}
			devhook.TraceSpan("RPC", "rpc."+q.m.name, "secondary-light", startMs, method)
		}
		if err != nil {
			return zero, err
		}
		return out, nil
	}
	if dispatch, ok := ssrDispatcherFromContext(ctx); ok {
		v, err := dispatch(ctx, q.m, in)
		if err != nil {
			return zero, err
		}
		if v == nil {
			return zero, nil
		}
		return v.(Out), nil
	}
	var out Out
	if err := callTransport(ctx, q.m, rawIn, &out); err != nil {
		return zero, err
	}
	return out, nil
}

// Resource creates a reactive *rx.Resource[Out] bound to ctx's *rx.Owner that
// automatically re-fetches when in(t) changes or when Invalidate is called.
func (q *QueryDef[In, Out]) Resource(ctx context.Context, in rx.Getter[In], opts ...rx.ResourceOption[Out]) *rx.Resource[Out] {
	cache, hasCache := QueryCacheFromContext(ctx)

	var (
		mu      sync.Mutex
		byKey   = make(map[string]In)
		lastKey string
		hasKey  bool
		force   bool
	)

	keyGetter := func(t *rx.Track) string {
		var val In
		if in != nil {
			val = in(t)
		}
		raw, err := q.m.codec.Marshal(val)
		if err != nil {
			return ""
		}
		k := string(raw)
		mu.Lock()
		byKey[k] = val
		lastKey = k
		hasKey = true
		mu.Unlock()
		return k
	}

	// Check if initial value is already in SWR cache so Resource starts in
	// ResourceRefreshing instead of ResourcePending.
	finalOpts := make([]rx.ResourceOption[Out], 0, len(opts)+2)
	if q.m.swr && hasCache {
		var initIn In
		if in != nil {
			initIn = in(rx.Untracked())
		}
		if raw, err := q.m.codec.Marshal(initIn); err == nil {
			if val, state := cache.peek(q.m.name, string(raw), time.Now()); state == cacheEntryStale {
				if typed, ok := val.(Out); ok {
					finalOpts = append(finalOpts, rx.WithInitial(typed), rx.WithKeepPrevious[Out]())
					mu.Lock()
					force = true
					mu.Unlock()
				}
			}
		}
	}
	finalOpts = append(finalOpts, opts...)

	res := rx.NewResourceSource[string, Out](ctx, keyGetter, func(fctx context.Context, key string) (Out, error) {
		mu.Lock()
		val := byKey[key]
		isForce := force
		force = false
		mu.Unlock()

		if isForce {
			fctx = withForceRefresh(fctx)
		}
		return q.Call(fctx, val)
	}, finalOpts...)

	if hasCache {
		if len(q.m.tags) > 0 {
			cache.registerProcTags(q.m.name, q.m.tags)
		}
		unsub := cache.subscribeInvalidation(q.m.name, func(targetKey string) {
			mu.Lock()
			cur := lastKey
			ready := hasKey
			if ready && (targetKey == "" || targetKey == cur) {
				force = true
			}
			mu.Unlock()
			if ready && (targetKey == "" || targetKey == cur) {
				res.Refetch()
			}
		})
		if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
			o.OnCleanup(unsub)
		}
	}

	return res
}

// Invalidate removes cached entries for q (or only the specified keys when
// len(keys) > 0) from ctx's per-runtime QueryCache and triggers active Resources
// to refetch.
func (q *QueryDef[In, Out]) Invalidate(ctx context.Context, keys ...In) {
	cache, ok := QueryCacheFromContext(ctx)
	if !ok {
		return
	}
	if len(keys) == 0 {
		cache.invalidateAll(q.m.name)
		return
	}
	encoded := make([]string, 0, len(keys))
	for _, k := range keys {
		raw, err := q.m.codec.Marshal(k)
		if err == nil {
			encoded = append(encoded, string(raw))
		}
	}
	cache.invalidateKeys(q.m.name, encoded)
}

// Call executes the Action. Calling an Action during an SSR GET render is
// forbidden and returns errcode.RPCActionInSSR.
func (a *ActionDef[In, Out]) Call(ctx context.Context, in In) (Out, error) {
	var zero Out
	if ctx == nil {
		ctx = context.Background()
	}
	if IsSSR(ctx) {
		return zero, errcode.New(errcode.RPCActionInSSR, "rpc.Action called during SSR GET: "+a.m.name, nil)
	}
	if fn, ok := transportFromContext(ctx); ok {
		var startMs float64
		if devhook.Enabled {
			startMs = devhook.NowMs()
		}
		var out Out
		err := fn(ctx, a.m.name, KindAction, a.m.codec, in, &out)
		if devhook.Enabled {
			devhook.TraceSpan("RPC", "rpc."+a.m.name, "secondary-light", startMs, "POST")
		}
		if err != nil {
			return zero, err
		}
		return out, nil
	}
	if dispatch, ok := ssrDispatcherFromContext(ctx); ok {
		v, err := dispatch(ctx, a.m, in)
		if err != nil {
			return zero, err
		}
		if v == nil {
			return zero, nil
		}
		return v.(Out), nil
	}
	rawIn, err := a.m.codec.Marshal(in)
	if err != nil {
		return zero, errcode.New(errcode.RPCBadRequest, "failed to encode action input", err)
	}
	var out Out
	if err := callTransport(ctx, a.m, rawIn, &out); err != nil {
		return zero, err
	}
	return out, nil
}

// Bind binds this ActionDef to an *rx.Action[In, Out] scoped to ctx's *rx.Owner.
func (a *ActionDef[In, Out]) Bind(ctx context.Context, opts ...rx.ActionOption) *rx.Action[In, Out] {
	return rx.NewAction(ctx, a.Call, opts...)
}

// Subscribe opens a server-sent event stream for this StreamDef and invokes
// onMsg for each decoded message or onErr for stream/transport errors.
//
// On native builds a connection that drops before the stream's end event is
// reopened with the server's retry: delay (at least 100 ms, backing off up to
// 30 s while connections deliver nothing, and giving up with an error after 8
// empty connections). A reconnect re-sends the original request body and adds a
// Last-Event-ID header, so the procedure should resume from LastEventID rather
// than replay from the start.
func (s *StreamDef[In, Out]) Subscribe(ctx context.Context, in In, onMsg func(Out), onErr func(error)) (cancel func()) {
	return s.SubscribeWith(ctx, in, onMsg, onErr)
}

// SubscribeWith is Subscribe with options. With OnDone the subscription
// reports exactly one StreamResult (completed, failed, truncated, canceled or
// deadline exceeded) after its last callback; SingleAttempt stops native
// reconnects for work that cannot resume.
func (s *StreamDef[In, Out]) SubscribeWith(ctx context.Context, in In, onMsg func(Out), onErr func(error), opts ...SubscribeOption) (cancel func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	var cfg subscribeConfig
	for _, o := range opts {
		if o != nil {
			o(&cfg)
		}
	}
	subCtx, subCancel := context.WithCancel(ctx)
	st := &streamState{single: cfg.single, resume: cfg.resume && !cfg.single, onDone: cfg.onDone, cancel: subCancel}
	rawIn, err := s.m.codec.Marshal(in)
	if err != nil {
		berr := errcode.New(errcode.RPCBadRequest, "failed to encode stream input", err)
		if onErr != nil {
			onErr(berr)
		}
		st.finish(subCtx, StreamFailed, berr)
		subCancel()
		return subCancel
	}
	context.AfterFunc(subCtx, func() { st.finish(subCtx, StreamCanceled, subCtx.Err()) })
	onRaw := func(raw []byte) {
		if !st.enter(subCtx) {
			return
		}
		defer st.exit()
		var out Out
		if err := s.m.codec.Unmarshal(raw, &out); err != nil {
			if onErr != nil {
				onErr(errcode.New(errcode.RPCBadRequest, "failed to decode stream message", err))
			}
			return
		}
		if onMsg != nil {
			onMsg(out)
		}
	}
	onError := func(err error) {
		if onErr == nil || !st.enter(subCtx) {
			return
		}
		defer st.exit()
		onErr(err)
	}
	if fn, ok := transportFromContext(subCtx); ok {
		// Why: a test transport serves the stream, so no connection is opened.
		feed := &StreamFeed{ctx: subCtx, codec: s.m.codec, st: st, onMsg: onRaw, onErr: onError}
		if err := fn(subCtx, s.m.name, KindStream, s.m.codec, in, feed); err != nil {
			feed.Fail(err)
		}
		return subCancel
	}
	subscribeTransport(subCtx, s.m, rawIn, st, onRaw, onError)
	return subCancel
}

// MultipartFile describes a file part for Upload. On js/wasm, Blob or a Body
// implementing JSBlob() (any, bool) enables zero-copy FormData uploads.
type MultipartFile struct {
	Field       string
	Filename    string
	ContentType string
	Size        int64
	Body        io.Reader
	Blob        any
}

// JSBlob returns an underlying JS Blob/File value if present, enabling
// zero-copy FormData uploads on js/wasm without importing web/device.
func (f MultipartFile) JSBlob() (any, bool) {
	if f.Blob != nil {
		return f.Blob, true
	}
	if f.Body != nil {
		if provider, ok := f.Body.(interface{ JSBlob() (any, bool) }); ok {
			return provider.JSBlob()
		}
	}
	return nil, false
}

// Upload sends a multipart/form-data request to path and decodes the JSON
// response into Out.
func Upload[Out any](ctx context.Context, path string, fields map[string]string, files []MultipartFile, onProgress func(sent, total int64)) (Out, error) {
	var zero Out
	if ctx == nil {
		ctx = context.Background()
	}
	var out Out
	if err := uploadTransport(ctx, path, fields, files, onProgress, &out); err != nil {
		return zero, err
	}
	return out, nil
}
