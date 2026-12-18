// Package fwlog provides a structured log/slog handler for GoWebFrameWerks
// browser (Wasm) and native applications with dynamic reactive log levels,
// automatic request/session/build/route correlation, and batched telemetry
// shipping.
//
// It lives in its own top-level package so minimal Wasm applications that do
// not import fwlog pay zero bytes for log/slog, fmt, or reflect.
package fwlog

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const (
	defaultMaxBatch      = 20
	defaultFlushInterval = 5 * time.Second
	defaultBatchLevel    = slog.LevelWarn
)

// Options configures a BrowserHandler.
type Options struct {
	// Level is an optional dynamic level variable. When nil, a new LevelVar is
	// created and initialized to slog.LevelDebug in dev builds or
	// slog.LevelInfo in production builds (-tags production).
	Level *slog.LevelVar

	// Endpoint is the optional server telemetry/log ingest URL (for example,
	// "/_fw/telemetry"). On Wasm, when empty, it is auto-discovered from
	// <meta name="fw-telemetry"> or window.__FW_TELEMETRY_ENDPOINT__.
	Endpoint string

	// BatchLevel is the minimum record level forwarded to Endpoint/Transport.
	// Zero defaults to slog.LevelWarn so debug and info records stay local in
	// the console while warnings and errors ship to the server.
	BatchLevel slog.Level

	// MaxBatch is the number of buffered records that triggers an immediate
	// flush. Values <= 0 default to 20.
	MaxBatch int

	// FlushInterval is the maximum time buffered records wait before flushing.
	// Values <= 0 default to 5s.
	FlushInterval time.Duration

	// BuildHash is attached as "buildHash" on every batched record. On Wasm,
	// when empty, it is auto-read from window.__FW_LOADER__.buildHash (with
	// fallback to <meta name="fw-build">).
	BuildHash string

	// RequestID is attached as "requestId" on every batched record. On Wasm,
	// when empty, it is auto-read from <meta name="fw-request-id">.
	RequestID string

	// SessionID is attached as "sessionId" on every batched record.
	SessionID string

	// RouteFn returns the current application route attached as "route" on
	// every batched record. On Wasm, when nil, it defaults to reading
	// window.location.pathname.
	RouteFn func() string

	// Transport sends a JSON batch payload to endpoint. When nil, Wasm builds
	// use navigator.sendBeacon (falling back to fetch with keepalive), and
	// native builds POST to absolute http:// or https:// endpoints.
	Transport func(endpoint string, payload []byte) error

	// Console enables writing structured leveled records to console.debug /
	// console.info / console.warn / console.error on Wasm, or to Writer
	// (default os.Stderr) on native builds. Use DefaultOptions for a preset
	// with Console set to true.
	Console bool

	// Writer overrides the native console destination when Console is true.
	// Ignored on Wasm. When nil on native, os.Stderr is used.
	Writer io.Writer

	// DisableRedaction disables automatic scrubbing of sensitive attribute keys,
	// auth headers, known API key prefixes, and sensitive URL query parameters
	// before encoding log records. Redaction is enabled by default.
	DisableRedaction bool
}

// DefaultOptions returns Options initialized with the recommended defaults,
// including Console enabled.
func DefaultOptions() Options {
	return Options{
		BatchLevel:    defaultBatchLevel,
		MaxBatch:      defaultMaxBatch,
		FlushInterval: defaultFlushInterval,
		Console:       true,
	}
}

type handlerFrame struct {
	group string
	attrs []slog.Attr
}

type sharedState struct {
	levelVar         *slog.LevelVar
	levelSig         *rx.Signal[slog.Level]
	endpoint         string
	batchLevel       slog.Level
	maxBatch         int
	flushEvery       time.Duration
	buildHash        string
	requestID        string
	sessionID        string
	routeFn          func() string
	transport        func(endpoint string, payload []byte) error
	console          bool
	writer           io.Writer
	disableRedaction bool

	mu            sync.Mutex
	batch         [][]byte
	timer         *time.Timer
	stopCtx       func() bool
	platformClose func()
	closed        bool
}

// BrowserHandler is a thread-safe slog.Handler that writes leveled structured
// records to the console and batches records at or above BatchLevel to a
// server ingest endpoint.
type BrowserHandler struct {
	state  *sharedState
	frames []handlerFrame
}

// NewBrowserHandler constructs a BrowserHandler wired to ctx (and its
// rx.Owner when present). On Wasm, empty Endpoint, RequestID, BuildHash, and
// RouteFn values are auto-discovered from the DOM/window, and
// window.__FW_SET_LOG_LEVEL__ is registered for live verbosity control.
func NewBrowserHandler(ctx context.Context, opts Options) *BrowserHandler {
	if ctx == nil {
		ctx = context.Background()
	}

	levelVar := opts.Level
	if levelVar == nil {
		levelVar = &slog.LevelVar{}
		levelVar.Set(defaultLevel())
	}

	batchLevel := opts.BatchLevel
	if batchLevel == 0 {
		batchLevel = defaultBatchLevel
	}

	maxBatch := opts.MaxBatch
	if maxBatch <= 0 {
		maxBatch = defaultMaxBatch
	}

	flushEvery := opts.FlushInterval
	if flushEvery <= 0 {
		flushEvery = defaultFlushInterval
	}

	endpoint := opts.Endpoint
	buildHash := opts.BuildHash
	requestID := opts.RequestID
	routeFn := opts.RouteFn
	discoverPlatformOptions(&endpoint, &buildHash, &requestID, &routeFn)

	transport := opts.Transport
	if transport == nil && endpoint != "" {
		transport = defaultTransport
	}

	st := &sharedState{
		levelVar:         levelVar,
		levelSig:         rx.New(levelVar.Level()),
		endpoint:         endpoint,
		batchLevel:       batchLevel,
		maxBatch:         maxBatch,
		flushEvery:       flushEvery,
		buildHash:        buildHash,
		requestID:        requestID,
		sessionID:        opts.SessionID,
		routeFn:          routeFn,
		transport:        transport,
		console:          opts.Console,
		writer:           opts.Writer,
		disableRedaction: opts.DisableRedaction,
	}

	h := &BrowserHandler{state: st}

	owner, hasOwner := rx.OwnerFromContext(ctx)
	alreadyClosed := ctx.Err() != nil || (hasOwner && owner.Disposed())
	if alreadyClosed {
		st.closed = true
		return h
	}

	if hasOwner {
		// Keep LevelSignal -> LevelVar synchronized when callers update the
		// reactive signal directly.
		rx.WatchSync(ctx, func(t *rx.Track) {
			st.levelVar.Set(st.levelSig.Get(t))
		})
		owner.OnCleanup(func() {
			_ = h.Close()
		})
	}

	if ctx.Done() != nil {
		sc := context.AfterFunc(ctx, func() {
			_ = h.Close()
		})
		st.mu.Lock()
		if st.closed {
			st.mu.Unlock()
			sc()
		} else {
			st.stopCtx = sc
			st.mu.Unlock()
		}
	}

	cleanup := installPlatformHooks(h)
	st.mu.Lock()
	if st.closed {
		st.mu.Unlock()
		if cleanup != nil {
			cleanup()
		}
	} else {
		st.platformClose = cleanup
		st.mu.Unlock()
	}

	return h
}

// NewLogger returns a *slog.Logger backed by NewBrowserHandler(ctx, opts).
func NewLogger(ctx context.Context, opts Options) *slog.Logger {
	return slog.New(NewBrowserHandler(ctx, opts))
}

func defaultLevel() slog.Level {
	if isProduction {
		return slog.LevelInfo
	}
	return slog.LevelDebug
}

// Enabled reports whether the handler handles records at level.
func (h *BrowserHandler) Enabled(_ context.Context, level slog.Level) bool {
	if h == nil || h.state == nil {
		return false
	}
	return level >= h.state.levelVar.Level()
}

// Handle formats r, optionally emits it to the console, and queues it for
// batched server shipping when r.Level >= BatchLevel.
func (h *BrowserHandler) Handle(_ context.Context, r slog.Record) error {
	if h == nil || h.state == nil {
		return nil
	}
	st := h.state

	wantConsole := st.console
	wantBatch := r.Level >= st.batchLevel && (st.endpoint != "" || st.transport != nil) && st.transport != nil
	if !wantConsole && !wantBatch {
		return nil
	}

	route := ""
	if st.routeFn != nil {
		route = st.routeFn()
	}

	payload := h.encodeRecord(r, route)

	if wantConsole {
		writeConsole(st.writer, r.Level, payload)
	}

	if wantBatch {
		h.enqueue(payload)
	}
	return nil
}

// WithAttrs returns a new BrowserHandler sharing the same level, reactive
// signal, and batch sink, with attrs attached to all subsequent records.
func (h *BrowserHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if h == nil || len(attrs) == 0 {
		return h
	}
	resolved := resolveAttrs(attrs)
	if len(resolved) == 0 {
		return h
	}
	nextFrames := make([]handlerFrame, len(h.frames), len(h.frames)+1)
	copy(nextFrames, h.frames)
	if len(nextFrames) > 0 {
		last := &nextFrames[len(nextFrames)-1]
		combined := make([]slog.Attr, len(last.attrs)+len(resolved))
		copy(combined, last.attrs)
		copy(combined[len(last.attrs):], resolved)
		last.attrs = combined
	} else {
		nextFrames = append(nextFrames, handlerFrame{attrs: resolved})
	}
	return &BrowserHandler{
		state:  h.state,
		frames: nextFrames,
	}
}

// WithGroup returns a new BrowserHandler sharing the same level, reactive
// signal, and batch sink, opening a named attribute group for subsequent
// attributes.
func (h *BrowserHandler) WithGroup(name string) slog.Handler {
	if h == nil || name == "" {
		return h
	}
	nextFrames := make([]handlerFrame, len(h.frames)+1)
	copy(nextFrames, h.frames)
	nextFrames[len(h.frames)] = handlerFrame{group: name}
	return &BrowserHandler{
		state:  h.state,
		frames: nextFrames,
	}
}

// SetLevel updates both the underlying slog.LevelVar and the reactive
// LevelSignal to lvl.
func (h *BrowserHandler) SetLevel(lvl slog.Level) {
	if h == nil || h.state == nil {
		return
	}
	h.state.levelVar.Set(lvl)
	h.state.levelSig.Set(lvl)
}

// Level returns the current minimum enabled log level.
func (h *BrowserHandler) Level() slog.Level {
	if h == nil || h.state == nil {
		return slog.LevelInfo
	}
	return h.state.levelVar.Level()
}

// LevelSignal returns the reactive signal tracking the handler's log level.
func (h *BrowserHandler) LevelSignal() *rx.Signal[slog.Level] {
	if h == nil || h.state == nil {
		return nil
	}
	return h.state.levelSig
}

// Flush immediately sends any buffered log records via the configured
// Transport. It returns nil if no records were buffered.
func (h *BrowserHandler) Flush() error {
	if h == nil || h.state == nil {
		return nil
	}
	return h.state.flush()
}

// Close stops pending flush timers, removes context and browser listeners, and
// performs a final flush of any buffered records. Close is safe to call
// multiple times.
func (h *BrowserHandler) Close() error {
	if h == nil || h.state == nil {
		return nil
	}
	st := h.state

	st.mu.Lock()
	if st.closed {
		st.mu.Unlock()
		return nil
	}
	st.closed = true
	timer := st.timer
	st.timer = nil
	stopCtx := st.stopCtx
	st.stopCtx = nil
	platformClose := st.platformClose
	st.platformClose = nil
	records := st.takeBatchLocked()
	st.mu.Unlock()

	if timer != nil {
		timer.Stop()
	}
	if stopCtx != nil {
		stopCtx()
	}
	if platformClose != nil {
		platformClose()
	}
	if len(records) == 0 || st.transport == nil {
		return nil
	}
	return st.sendBatch(records)
}

func (h *BrowserHandler) enqueue(record []byte) {
	st := h.state
	var immediate [][]byte

	st.mu.Lock()
	if st.closed {
		st.mu.Unlock()
		return
	}
	st.batch = append(st.batch, record)
	if len(st.batch) >= st.maxBatch {
		immediate = st.takeBatchLocked()
		if st.timer != nil {
			st.timer.Stop()
			st.timer = nil
		}
	} else if st.timer == nil {
		st.timer = time.AfterFunc(st.flushEvery, func() {
			st.onTimer()
		})
	}
	st.mu.Unlock()

	if len(immediate) > 0 {
		_ = st.sendBatch(immediate)
	}
}

func (st *sharedState) onTimer() {
	st.mu.Lock()
	st.timer = nil
	if st.closed || len(st.batch) == 0 {
		st.mu.Unlock()
		return
	}
	records := st.takeBatchLocked()
	st.mu.Unlock()

	_ = st.sendBatch(records)
}

func (st *sharedState) flush() error {
	st.mu.Lock()
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	records := st.takeBatchLocked()
	st.mu.Unlock()

	if len(records) == 0 || st.transport == nil {
		return nil
	}
	return st.sendBatch(records)
}

func (st *sharedState) takeBatchLocked() [][]byte {
	if len(st.batch) == 0 {
		return nil
	}
	out := st.batch
	st.batch = nil
	return out
}

func (st *sharedState) sendBatch(records [][]byte) error {
	if st.transport == nil || len(records) == 0 {
		return nil
	}
	totalLen := 32
	for _, rec := range records {
		totalLen += len(rec) + 1
	}
	buf := make([]byte, 0, totalLen)
	buf = append(buf, `{"type":"logs","records":[`...)
	for i, rec := range records {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, rec...)
	}
	buf = append(buf, "]}"...)
	return st.transport(st.endpoint, buf)
}

func (h *BrowserHandler) encodeRecord(r slog.Record, route string) []byte {
	st := h.state
	redact := !st.disableRedaction
	enc := attrEncoder{
		buf:    make([]byte, 0, 256),
		redact: redact,
	}
	enc.buf = append(enc.buf, '{')

	if !r.Time.IsZero() {
		enc.writeStringField("time", r.Time.UTC().Format(time.RFC3339Nano))
	}
	enc.writeStringField("level", r.Level.String())
	msg := r.Message
	if redact {
		msg = redactString(msg)
	}
	enc.writeStringField("msg", msg)

	if st.requestID != "" {
		enc.writeStringField("requestId", st.requestID)
	}
	if st.sessionID != "" {
		enc.writeStringField("sessionId", st.sessionID)
	}
	if st.buildHash != "" {
		enc.writeStringField("buildHash", st.buildHash)
	}
	if route != "" {
		enc.writeStringField("route", route)
	}

	for _, f := range h.frames {
		if f.group != "" {
			enc.pending = append(enc.pending, f.group)
			if redact && isSensitiveKey(f.group) {
				enc.forceRedact = true
			}
		}
		for _, a := range f.attrs {
			enc.writeAttr(a)
		}
	}

	r.Attrs(func(a slog.Attr) bool {
		enc.writeAttr(a)
		return true
	})

	for enc.openGroups > 0 {
		enc.buf = append(enc.buf, '}')
		enc.openGroups--
	}
	enc.buf = append(enc.buf, '}')
	return enc.buf
}

func resolveAttrs(attrs []slog.Attr) []slog.Attr {
	var out []slog.Attr
	for _, a := range attrs {
		a.Value = a.Value.Resolve()
		if a.Equal(slog.Attr{}) {
			continue
		}
		if a.Value.Kind() == slog.KindGroup {
			sub := resolveAttrs(a.Value.Group())
			if len(sub) == 0 {
				continue
			}
			a.Value = slog.GroupValue(sub...)
		}
		out = append(out, a)
	}
	return out
}

func parseLevelString(s string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn", "warning":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	default:
		return 0, false
	}
}

type attrEncoder struct {
	buf         []byte
	pending     []string
	openGroups  int
	needComma   bool
	redact      bool
	forceRedact bool
}

func (e *attrEncoder) writeStringField(key, val string) {
	if e.needComma {
		e.buf = append(e.buf, ',')
	}
	e.buf = appendJSONString(e.buf, key)
	e.buf = append(e.buf, ':')
	e.buf = appendJSONString(e.buf, val)
	e.needComma = true
}

func (e *attrEncoder) writeAttr(a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	if a.Value.Kind() == slog.KindGroup {
		gs := a.Value.Group()
		if len(gs) == 0 {
			return
		}
		if a.Key == "" {
			for _, ga := range gs {
				e.writeAttr(ga)
			}
			return
		}
		savedPending := len(e.pending)
		targetOpen := e.openGroups + savedPending
		savedForce := e.forceRedact
		if e.redact && isSensitiveKey(a.Key) {
			e.forceRedact = true
		}
		e.pending = append(e.pending, a.Key)
		for _, ga := range gs {
			e.writeAttr(ga)
		}
		e.forceRedact = savedForce
		if len(e.pending) > savedPending {
			e.pending = e.pending[:savedPending]
			return
		}
		for e.openGroups > targetOpen {
			e.buf = append(e.buf, '}')
			e.openGroups--
		}
		return
	}

	for _, g := range e.pending {
		if e.needComma {
			e.buf = append(e.buf, ',')
		}
		e.buf = appendJSONString(e.buf, g)
		e.buf = append(e.buf, ':', '{')
		e.openGroups++
		e.needComma = false
	}
	e.pending = e.pending[:0]

	if e.needComma {
		e.buf = append(e.buf, ',')
	}
	e.buf = appendJSONString(e.buf, a.Key)
	e.buf = append(e.buf, ':')
	if e.redact && (e.forceRedact || isSensitiveKey(a.Key)) {
		e.buf = appendJSONString(e.buf, redactedValue)
	} else {
		e.buf = appendJSONValue(e.buf, a.Value, e.redact)
	}
	e.needComma = true
}

func appendJSONValue(dst []byte, v slog.Value, redact bool) []byte {
	switch v.Kind() {
	case slog.KindString:
		s := v.String()
		if redact {
			s = redactString(s)
		}
		return appendJSONString(dst, s)
	case slog.KindInt64:
		return strconv.AppendInt(dst, v.Int64(), 10)
	case slog.KindUint64:
		return strconv.AppendUint(dst, v.Uint64(), 10)
	case slog.KindFloat64:
		f := v.Float64()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return appendJSONString(dst, strconv.FormatFloat(f, 'g', -1, 64))
		}
		return strconv.AppendFloat(dst, f, 'g', -1, 64)
	case slog.KindBool:
		return strconv.AppendBool(dst, v.Bool())
	case slog.KindDuration:
		return appendJSONString(dst, v.Duration().String())
	case slog.KindTime:
		return appendJSONString(dst, v.Time().UTC().Format(time.RFC3339Nano))
	case slog.KindAny:
		return appendJSONAny(dst, v.Any(), redact)
	default:
		s := v.String()
		if redact {
			s = redactString(s)
		}
		return appendJSONString(dst, s)
	}
}

func appendJSONAny(dst []byte, v any, redact bool) []byte {
	switch x := v.(type) {
	case nil:
		return append(dst, "null"...)
	case string:
		if redact {
			x = redactString(x)
		}
		return appendJSONString(dst, x)
	case error:
		s := x.Error()
		if redact {
			s = redactString(s)
		}
		return appendJSONString(dst, s)
	case bool:
		return strconv.AppendBool(dst, x)
	case int:
		return strconv.AppendInt(dst, int64(x), 10)
	case int64:
		return strconv.AppendInt(dst, x, 10)
	case uint64:
		return strconv.AppendUint(dst, x, 10)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return appendJSONString(dst, strconv.FormatFloat(x, 'g', -1, 64))
		}
		return strconv.AppendFloat(dst, x, 'g', -1, 64)
	case fmt.Stringer:
		s := x.String()
		if redact {
			s = redactString(s)
		}
		return appendJSONString(dst, s)
	default:
		s := fmt.Sprint(x)
		if redact {
			s = redactString(s)
		}
		return appendJSONString(dst, s)
	}
}

func appendJSONString(dst []byte, s string) []byte {
	const hexDigits = "0123456789abcdef"
	dst = append(dst, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			dst = append(dst, '\\', '"')
		case '\\':
			dst = append(dst, '\\', '\\')
		case '\b':
			dst = append(dst, '\\', 'b')
		case '\f':
			dst = append(dst, '\\', 'f')
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			if c < 0x20 {
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0x0f])
			} else {
				dst = append(dst, c)
			}
		}
	}
	return append(dst, '"')
}
