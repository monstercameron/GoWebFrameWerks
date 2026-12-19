//go:build !js || !wasm

package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

const (
	maxTelemetryBodyBytes = 64 << 10 // 64 KiB
	maxMetricSeries       = 1024
	otlpQueueCapacity     = 1024
	otlpBatchMax          = 64
	otlpFlushInterval     = 2 * time.Second
)

var defaultLatencyBuckets = [...]float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

func attachClientTelemetry(_ *App, _ *telemetryConfig) {}

// WithTelemetryClient configures a custom *http.Client used for asynchronous
// OTLP/HTTP JSON trace exports.
func WithTelemetryClient(hc *http.Client) TelemetryOption {
	return telemetryOptFn(func(c *telemetryConfig) {
		c.httpClient = hc
	})
}

// WithSymbolMapFile configures the path to an app.<hash>.sym.json file (matching
// the format emitted by `fw release`) so the server automatically symbolicates
// wasm-function[N] frames in incoming crash beacons.
func WithSymbolMapFile(path string) TelemetryOption {
	return telemetryOptFn(func(c *telemetryConfig) {
		c.symbolMapFile = path
	})
}

const maxRequestIDLen = 128

func sanitizeRequestIDIfValid(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxRequestIDLen {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return ""
		}
	}
	return s
}

func resolveRequestID(r *http.Request) string {
	if r != nil {
		if id := sanitizeRequestIDIfValid(r.Header.Get(HeaderFWRequestID)); id != "" {
			return id
		}
		if id := RequestIDFromContext(r.Context()); id != "" {
			return id
		}
	}
	return newRequestID()
}

type symbolMapPayload struct {
	Functions map[int]string `json:"functions"`
}

func parseSymbolMapJSON(raw []byte) (map[int]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var sm symbolMapPayload
	if err := json.Unmarshal(raw, &sm); err != nil {
		return nil, err
	}
	if len(sm.Functions) == 0 {
		return nil, nil
	}
	return sm.Functions, nil
}

func symbolicateStack(stack string, symMap map[int]string) string {
	if stack == "" || len(symMap) == 0 {
		return ""
	}
	const prefix = "wasm-function["
	if !strings.Contains(stack, prefix) {
		return stack
	}
	var b strings.Builder
	b.Grow(len(stack) + 64)
	rem := stack
	for {
		idx := strings.Index(rem, prefix)
		if idx < 0 {
			b.WriteString(rem)
			return b.String()
		}
		numStart := idx + len(prefix)
		endRel := strings.IndexByte(rem[numStart:], ']')
		if endRel <= 0 {
			b.WriteString(rem[:numStart])
			rem = rem[numStart:]
			continue
		}
		numStr := rem[numStart : numStart+endRel]
		fnIdx, err := strconv.Atoi(numStr)
		if err != nil {
			b.WriteString(rem[:numStart+endRel+1])
			rem = rem[numStart+endRel+1:]
			continue
		}
		name, ok := symMap[fnIdx]
		if !ok || name == "" {
			b.WriteString(rem[:numStart+endRel+1])
			rem = rem[numStart+endRel+1:]
			continue
		}
		b.WriteString(rem[:idx])
		b.WriteString(name)
		rem = rem[numStart+endRel+1:]
	}
}

// StartClientTelemetry is a no-op stub on non-Wasm targets so shared app code
// compiles cleanly.
func StartClientTelemetry(_ context.Context, _ string, _ string) func() {
	return func() {}
}

// Shutdown flushes any buffered telemetry exporters (such as OTLP spans) and
// releases background telemetry goroutines. It is safe to call multiple times
// or on an App without telemetry configured.
func (a *App) Shutdown(ctx context.Context) error {
	if a == nil || a.telemetry == nil {
		return nil
	}
	tr := a.telemetry.runtime.Load()
	if tr == nil || tr.exporter == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return tr.exporter.close(ctx)
}

// Close flushes and stops any background telemetry exporters using a bounded
// default timeout. It is safe to call multiple times or on an App without
// telemetry configured.
func (a *App) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return a.Shutdown(ctx)
}

func (a *App) ensureTelemetryRuntime(buildHash string, logger *slog.Logger) *telemetryRuntime {
	if a == nil || a.telemetry == nil {
		return nil
	}
	if tr := a.telemetry.runtime.Load(); tr != nil {
		if logger != nil {
			tr.logger.Store(logger)
		}
		return tr
	}
	tr := newTelemetryRuntime(a.telemetry, buildHash, logger)
	if a.telemetry.runtime.CompareAndSwap(nil, tr) {
		return tr
	}
	// Another goroutine initialized first; close our unused exporter.
	if tr.exporter != nil {
		_ = tr.exporter.close(context.Background())
	}
	existing := a.telemetry.runtime.Load()
	if existing != nil && logger != nil {
		existing.logger.Store(logger)
	}
	return existing
}

type telemetryRuntime struct {
	cfg       *telemetryConfig
	buildHash string
	logger    atomic.Pointer[slog.Logger]

	httpReqs *counterVec
	httpDur  *histVec
	rpcCalls *counterVec
	rpcDur   *histVec
	crashes  *counterVec
	vitalsN  *counterVec
	vitalsS  *floatSumVec
	symMap   map[int]string

	exporter *otlpExporter
}

func newTelemetryRuntime(cfg *telemetryConfig, buildHash string, logger *slog.Logger) *telemetryRuntime {
	tr := &telemetryRuntime{
		cfg:       cfg,
		buildHash: buildHash,
		httpReqs:  newCounterVec(maxMetricSeries),
		httpDur:   newHistVec(maxMetricSeries),
		rpcCalls:  newCounterVec(maxMetricSeries),
		rpcDur:    newHistVec(maxMetricSeries),
		crashes:   newCounterVec(maxMetricSeries),
		vitalsN:   newCounterVec(maxMetricSeries),
		vitalsS:   newFloatSumVec(maxMetricSeries),
	}
	if logger != nil {
		tr.logger.Store(logger)
	}
	if len(cfg.symbolMapJSON) > 0 {
		if sm, err := parseSymbolMapJSON(cfg.symbolMapJSON); err != nil {
			tr.log().Warn("failed to parse telemetry symbol map", "err", err)
		} else {
			tr.symMap = sm
		}
	} else if cfg.symbolMapFile != "" {
		if raw, err := os.ReadFile(cfg.symbolMapFile); err != nil {
			tr.log().Warn("failed to read telemetry symbol map file", "path", cfg.symbolMapFile, "err", err)
		} else if sm, err := parseSymbolMapJSON(raw); err != nil {
			tr.log().Warn("failed to parse telemetry symbol map file", "path", cfg.symbolMapFile, "err", err)
		} else {
			tr.symMap = sm
		}
	}
	if tracesURL := otlpTracesURL(cfg.endpoint); tracesURL != "" {
		var hc *http.Client
		if c, ok := cfg.httpClient.(*http.Client); ok && c != nil {
			hc = c
		}
		tr.exporter = newOTLPExporter(tracesURL, cfg.serviceName, buildHash, hc)
	}
	return tr
}

func (tr *telemetryRuntime) log() *slog.Logger {
	if l := tr.logger.Load(); l != nil {
		return l
	}
	return slog.Default()
}

// --- Lock-minimal counters and fixed-bucket histograms ---

type counterVec struct {
	mu      sync.RWMutex
	maxSize int
	series  map[string]*atomic.Uint64
}

func newCounterVec(maxSize int) *counterVec {
	return &counterVec{
		maxSize: maxSize,
		series:  make(map[string]*atomic.Uint64),
	}
}

func (cv *counterVec) inc(key string) {
	c := cv.getOrCreate(key)
	c.Add(1)
}

func (cv *counterVec) getOrCreate(key string) *atomic.Uint64 {
	cv.mu.RLock()
	if c, ok := cv.series[key]; ok {
		cv.mu.RUnlock()
		return c
	}
	cv.mu.RUnlock()

	cv.mu.Lock()
	defer cv.mu.Unlock()
	if c, ok := cv.series[key]; ok {
		return c
	}
	if len(cv.series) >= cv.maxSize {
		key = otherSeriesKey(key)
		if c, ok := cv.series[key]; ok {
			return c
		}
	}
	c := &atomic.Uint64{}
	cv.series[key] = c
	return c
}

type counterSample struct {
	key string
	val uint64
}

func (cv *counterVec) snapshot() []counterSample {
	cv.mu.RLock()
	out := make([]counterSample, 0, len(cv.series))
	for k, c := range cv.series {
		out = append(out, counterSample{key: k, val: c.Load()})
	}
	cv.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

type floatSumVec struct {
	mu      sync.RWMutex
	maxSize int
	series  map[string]*atomicFloat64
}

func newFloatSumVec(maxSize int) *floatSumVec {
	return &floatSumVec{
		maxSize: maxSize,
		series:  make(map[string]*atomicFloat64),
	}
}

func (fv *floatSumVec) add(key string, delta float64) {
	if math.IsNaN(delta) || math.IsInf(delta, 0) || delta < 0 {
		return
	}
	fv.getOrCreate(key).add(delta)
}

func (fv *floatSumVec) getOrCreate(key string) *atomicFloat64 {
	fv.mu.RLock()
	if v, ok := fv.series[key]; ok {
		fv.mu.RUnlock()
		return v
	}
	fv.mu.RUnlock()

	fv.mu.Lock()
	defer fv.mu.Unlock()
	if v, ok := fv.series[key]; ok {
		return v
	}
	if len(fv.series) >= fv.maxSize {
		key = otherSeriesKey(key)
		if v, ok := fv.series[key]; ok {
			return v
		}
	}
	v := &atomicFloat64{}
	fv.series[key] = v
	return v
}

type floatSample struct {
	key string
	val float64
}

func (fv *floatSumVec) snapshot() []floatSample {
	fv.mu.RLock()
	out := make([]floatSample, 0, len(fv.series))
	for k, v := range fv.series {
		out = append(out, floatSample{key: k, val: v.load()})
	}
	fv.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

type atomicFloat64 struct {
	bits atomic.Uint64
}

func (f *atomicFloat64) add(delta float64) {
	for {
		old := f.bits.Load()
		next := math.Float64bits(math.Float64frombits(old) + delta)
		if f.bits.CompareAndSwap(old, next) {
			return
		}
	}
}

func (f *atomicFloat64) load() float64 {
	return math.Float64frombits(f.bits.Load())
}

type latencyHistogram struct {
	buckets  [len(defaultLatencyBuckets)]atomic.Uint64
	overflow atomic.Uint64
	sum      atomicFloat64
}

func (h *latencyHistogram) observe(seconds float64) {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		return
	}
	h.sum.add(seconds)
	for i, upper := range defaultLatencyBuckets {
		if seconds <= upper {
			h.buckets[i].Add(1)
			return
		}
	}
	h.overflow.Add(1)
}

type histSnapshot struct {
	key     string
	buckets [len(defaultLatencyBuckets)]uint64
	count   uint64
	sum     float64
}

type histVec struct {
	mu      sync.RWMutex
	maxSize int
	series  map[string]*latencyHistogram
}

func newHistVec(maxSize int) *histVec {
	return &histVec{
		maxSize: maxSize,
		series:  make(map[string]*latencyHistogram),
	}
}

func (hv *histVec) observe(key string, seconds float64) {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		return
	}
	hv.getOrCreate(key).observe(seconds)
}

func (hv *histVec) getOrCreate(key string) *latencyHistogram {
	hv.mu.RLock()
	if h, ok := hv.series[key]; ok {
		hv.mu.RUnlock()
		return h
	}
	hv.mu.RUnlock()

	hv.mu.Lock()
	defer hv.mu.Unlock()
	if h, ok := hv.series[key]; ok {
		return h
	}
	if len(hv.series) >= hv.maxSize {
		key = otherSeriesKey(key)
		if h, ok := hv.series[key]; ok {
			return h
		}
	}
	h := &latencyHistogram{}
	hv.series[key] = h
	return h
}

func (hv *histVec) snapshot() []histSnapshot {
	hv.mu.RLock()
	out := make([]histSnapshot, 0, len(hv.series))
	for k, h := range hv.series {
		var s histSnapshot
		s.key = k
		var cum uint64
		for i := range defaultLatencyBuckets {
			cum += h.buckets[i].Load()
			s.buckets[i] = cum
		}
		s.count = cum + h.overflow.Load()
		s.sum = h.sum.load()
		out = append(out, s)
	}
	hv.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// --- Label encoding helpers (unit separator \x1f never appears in clean labels) ---

func encodeLabels(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(pairs[i])
		b.WriteString(`="`)
		writePromEscaped(&b, pairs[i+1])
		b.WriteByte('"')
	}
	return b.String()
}

func otherSeriesKey(key string) string {
	// Preserve label names with "__other__" placeholder when cardinality cap is reached.
	_ = key
	return `overflow="__other__"`
}

func writePromEscaped(b *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '"':
			b.WriteString(`\"`)
		default:
			b.WriteByte(s[i])
		}
	}
}

func (tr *telemetryRuntime) renderPrometheus(w http.ResponseWriter) {
	var b strings.Builder
	b.Grow(2048)

	writeCounterFamily(&b,
		"fw_http_requests_total",
		"Total number of HTTP requests handled.",
		tr.httpReqs.snapshot(),
	)
	writeHistFamily(&b,
		"fw_http_request_duration_seconds",
		"HTTP request duration in seconds.",
		tr.httpDur.snapshot(),
	)
	writeCounterFamily(&b,
		"fw_rpc_calls_total",
		"Total number of RPC calls handled.",
		tr.rpcCalls.snapshot(),
	)
	writeHistFamily(&b,
		"fw_rpc_duration_seconds",
		"RPC call duration in seconds.",
		tr.rpcDur.snapshot(),
	)
	writeCounterFamily(&b,
		"fw_client_crashes_total",
		"Total number of client Wasm crash beacons ingested.",
		tr.crashes.snapshot(),
	)
	writeCounterFamily(&b,
		"fw_web_vitals_total",
		"Total number of client Web Vital observations ingested.",
		tr.vitalsN.snapshot(),
	)
	writeFloatCounterFamily(&b,
		"fw_web_vitals_sum",
		"Sum of client Web Vital values ingested.",
		tr.vitalsS.snapshot(),
	)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, b.String())
}

func writeCounterFamily(b *strings.Builder, name, help string, samples []counterSample) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteByte('\n')
	b.WriteString("# TYPE ")
	b.WriteString(name)
	b.WriteString(" counter\n")
	for _, s := range samples {
		b.WriteString(name)
		b.WriteByte('{')
		b.WriteString(s.key)
		b.WriteString("} ")
		b.WriteString(strconv.FormatUint(s.val, 10))
		b.WriteByte('\n')
	}
}

func writeFloatCounterFamily(b *strings.Builder, name, help string, samples []floatSample) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteByte('\n')
	b.WriteString("# TYPE ")
	b.WriteString(name)
	b.WriteString(" counter\n")
	for _, s := range samples {
		b.WriteString(name)
		b.WriteByte('{')
		b.WriteString(s.key)
		b.WriteString("} ")
		b.WriteString(strconv.FormatFloat(s.val, 'g', -1, 64))
		b.WriteByte('\n')
	}
}

func writeHistFamily(b *strings.Builder, name, help string, samples []histSnapshot) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteByte('\n')
	b.WriteString("# TYPE ")
	b.WriteString(name)
	b.WriteString(" histogram\n")
	for _, s := range samples {
		for i, upper := range defaultLatencyBuckets {
			b.WriteString(name)
			b.WriteString("_bucket{")
			if s.key != "" {
				b.WriteString(s.key)
				b.WriteByte(',')
			}
			b.WriteString(`le="`)
			b.WriteString(strconv.FormatFloat(upper, 'g', -1, 64))
			b.WriteString(`"} `)
			b.WriteString(strconv.FormatUint(s.buckets[i], 10))
			b.WriteByte('\n')
		}
		b.WriteString(name)
		b.WriteString("_bucket{")
		if s.key != "" {
			b.WriteString(s.key)
			b.WriteByte(',')
		}
		b.WriteString(`le="+Inf"} `)
		b.WriteString(strconv.FormatUint(s.count, 10))
		b.WriteByte('\n')

		b.WriteString(name)
		b.WriteString("_sum{")
		b.WriteString(s.key)
		b.WriteString("} ")
		b.WriteString(strconv.FormatFloat(s.sum, 'g', -1, 64))
		b.WriteByte('\n')

		b.WriteString(name)
		b.WriteString("_count{")
		b.WriteString(s.key)
		b.WriteString("} ")
		b.WriteString(strconv.FormatUint(s.count, 10))
		b.WriteByte('\n')
	}
}

// --- Client telemetry beacon ingest (POST /_fw/telemetry) ---

type telemetryLogEntry struct {
	Level     string         `json:"level"`
	Message   string         `json:"message"`
	Attrs     map[string]any `json:"attrs"`
	RequestID string         `json:"requestId"`
	SessionID string         `json:"sessionId"`
	Route     string         `json:"route"`
	BuildHash string         `json:"buildHash"`
}

type telemetryBeaconPayload struct {
	Type          string              `json:"type"`
	Code          int                 `json:"code"`
	Error         string              `json:"error"`
	Stack         string              `json:"stack"`
	RequestID     string              `json:"requestId"`
	SessionID     string              `json:"sessionId"`
	Route         string              `json:"route"`
	RecentActions []json.RawMessage   `json:"recentActions"`
	Name          string              `json:"name"`
	Value         float64             `json:"value"`
	Rating        string              `json:"rating"`
	BuildHash     string              `json:"buildHash"`
	URL           string              `json:"url"`
	Level         string              `json:"level"`
	Message       string              `json:"message"`
	Attrs         map[string]any      `json:"attrs"`
	Entries       []telemetryLogEntry `json:"entries"`
	Records       []map[string]any    `json:"records"`
}

func normalizeRecentActions(raw []json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		var s string
		if err := json.Unmarshal(item, &s); err == nil {
			if s != "" {
				out = append(out, s)
			}
			continue
		}
		var obj struct {
			Kind   string `json:"kind"`
			Target string `json:"target"`
		}
		if err := json.Unmarshal(item, &obj); err == nil {
			switch {
			case obj.Kind != "" && obj.Target != "":
				out = append(out, obj.Kind+" "+obj.Target)
			case obj.Kind != "":
				out = append(out, obj.Kind)
			case obj.Target != "":
				out = append(out, obj.Target)
			}
		}
	}
	return out
}

func recordMapToLogEntry(rec map[string]any) telemetryLogEntry {
	var e telemetryLogEntry
	if len(rec) == 0 {
		return e
	}
	attrs := make(map[string]any, len(rec))
	for k, v := range rec {
		s, isStr := v.(string)
		switch k {
		case "level":
			if isStr {
				e.Level = s
			}
		case "msg", "message":
			if isStr && e.Message == "" {
				e.Message = s
			}
		case "requestId":
			if isStr {
				e.RequestID = s
			}
		case "sessionId":
			if isStr {
				e.SessionID = s
			}
		case "route":
			if isStr {
				e.Route = s
			}
		case "buildHash":
			if isStr {
				e.BuildHash = s
			}
		case "time":
			// Preserve client timestamp under a non-colliding attribute key if non-empty.
			if isStr && s != "" {
				attrs["client_time"] = s
			}
		default:
			attrs[k] = v
		}
	}
	if len(attrs) > 0 {
		e.Attrs = attrs
	}
	return e
}

func parseClientLogLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// scrubTelemetryAttrs recursively redacts secrets from client log attributes
// before they reach server logs. Map keys are scrubbed as well so callers
// cannot smuggle secrets into attribute names.
func scrubTelemetryAttrs(attrs map[string]any) map[string]any {
	if len(attrs) == 0 {
		return attrs
	}
	out := make(map[string]any, len(attrs))
	for k, v := range attrs {
		out[scrubTelemetryText(k)] = scrubTelemetryValue(v)
	}
	return out
}

func scrubTelemetryValue(v any) any {
	switch x := v.(type) {
	case string:
		return scrubTelemetryText(x)
	case map[string]any:
		return scrubTelemetryAttrs(x)
	case []any:
		if len(x) == 0 {
			return x
		}
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = scrubTelemetryValue(elem)
		}
		return out
	default:
		return v
	}
}

func (tr *telemetryRuntime) logClientEntry(ctx context.Context, entry telemetryLogEntry) {
	entry.Message = scrubTelemetryText(entry.Message)
	entry.RequestID = scrubTelemetryText(entry.RequestID)
	entry.SessionID = scrubTelemetryText(entry.SessionID)
	entry.Route = scrubTelemetryText(entry.Route)
	entry.BuildHash = scrubTelemetryText(entry.BuildHash)
	entry.Attrs = scrubTelemetryAttrs(entry.Attrs)
	args := make([]any, 0, 10+len(entry.Attrs)*2)
	args = append(args,
		"source", "client",
		"request_id", entry.RequestID,
		"session_id", entry.SessionID,
		"route", entry.Route,
		"build_hash", entry.BuildHash,
	)
	for k, v := range entry.Attrs {
		switch k {
		case "source", "request_id", "session_id", "route", "build_hash":
			continue
		default:
			args = append(args, k, v)
		}
	}
	msg := entry.Message
	if msg == "" {
		msg = "client log"
	}
	tr.log().Log(ctx, parseClientLogLevel(entry.Level), msg, args...)
}

func (tr *telemetryRuntime) handleIngest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	if r.Body == nil {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTelemetryBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}

	var p telemetryBeaconPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}

	if p.RequestID == "" {
		if id := sanitizeRequestIDIfValid(r.Header.Get(HeaderFWRequestID)); id != "" {
			p.RequestID = id
		} else if id := sanitizeRequestIDIfValid(r.Header.Get("X-FW-Correlation-ID")); id != "" {
			p.RequestID = id
		}
	}

	// Scrub all inbound beacon strings at ingest before metrics, logging,
	// symbolication, or callbacks so client-side secrets/PII cannot leak.
	p.Error = scrubTelemetryText(p.Error)
	p.Stack = scrubTelemetryText(p.Stack)
	p.RequestID = scrubTelemetryText(p.RequestID)
	p.SessionID = scrubTelemetryText(p.SessionID)
	p.Route = scrubTelemetryText(p.Route)
	p.Name = scrubTelemetryText(p.Name)
	p.Rating = scrubTelemetryText(p.Rating)
	p.BuildHash = scrubTelemetryText(p.BuildHash)
	p.URL = scrubTelemetryText(p.URL)
	p.Message = scrubTelemetryText(p.Message)
	userAgent := scrubTelemetryText(r.UserAgent())

	now := time.Now().UTC()
	buildLabel := p.BuildHash
	if buildLabel == "" {
		buildLabel = "unknown"
	}

	switch p.Type {
	case "crash":
		codeStr := strconv.Itoa(p.Code)
		tr.crashes.inc(encodeLabels("build_hash", buildLabel, "code", codeStr))
		symStack := symbolicateStack(p.Stack, tr.symMap)
		recentActions := normalizeRecentActions(p.RecentActions)
		for i := range recentActions {
			recentActions[i] = scrubTelemetryText(recentActions[i])
		}
		tr.log().Error("client wasm crash beacon",
			"request_id", p.RequestID,
			"build_hash", p.BuildHash,
			"route", p.Route,
			"code", p.Code,
			"error", p.Error,
			"symbolicated_stack", symStack,
			"url", p.URL,
			"user_agent", userAgent,
		)
		if tr.cfg.onClientCrash != nil {
			tr.cfg.onClientCrash(ClientCrashReport{
				BuildHash:         p.BuildHash,
				Code:              p.Code,
				Error:             p.Error,
				Stack:             p.Stack,
				SymbolicatedStack: symStack,
				RequestID:         p.RequestID,
				Route:             p.Route,
				RecentActions:     recentActions,
				URL:               p.URL,
				UserAgent:         userAgent,
				ReceivedAt:        now,
			})
		}
		w.WriteHeader(http.StatusNoContent)

	case "vital":
		if p.Name == "" || math.IsNaN(p.Value) || math.IsInf(p.Value, 0) || p.Value < 0 {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		rating := p.Rating
		if rating == "" {
			rating = "unknown"
		}
		labels := encodeLabels("name", p.Name, "rating", rating, "build_hash", buildLabel)
		tr.vitalsN.inc(labels)
		tr.vitalsS.add(labels, p.Value)
		tr.log().Info("client web vital beacon",
			"request_id", p.RequestID,
			"name", p.Name,
			"value", p.Value,
			"rating", p.Rating,
			"build_hash", p.BuildHash,
			"url", p.URL,
		)
		if tr.cfg.onWebVital != nil {
			tr.cfg.onWebVital(WebVitalReport{
				Name:       p.Name,
				Value:      p.Value,
				Rating:     p.Rating,
				BuildHash:  p.BuildHash,
				RequestID:  p.RequestID,
				URL:        p.URL,
				ReceivedAt: now,
			})
		}
		w.WriteHeader(http.StatusNoContent)

	case "log":
		tr.logClientEntry(r.Context(), telemetryLogEntry{
			Level:     p.Level,
			Message:   p.Message,
			Attrs:     p.Attrs,
			RequestID: p.RequestID,
			SessionID: p.SessionID,
			Route:     p.Route,
			BuildHash: p.BuildHash,
		})
		w.WriteHeader(http.StatusNoContent)

	case "log_batch", "logs":
		for _, entry := range p.Entries {
			if entry.RequestID == "" {
				entry.RequestID = p.RequestID
			}
			if entry.SessionID == "" {
				entry.SessionID = p.SessionID
			}
			if entry.Route == "" {
				entry.Route = p.Route
			}
			if entry.BuildHash == "" {
				entry.BuildHash = p.BuildHash
			}
			tr.logClientEntry(r.Context(), entry)
		}
		for _, rec := range p.Records {
			entry := recordMapToLogEntry(rec)
			if entry.RequestID == "" {
				entry.RequestID = p.RequestID
			}
			if entry.SessionID == "" {
				entry.SessionID = p.SessionID
			}
			if entry.Route == "" {
				entry.Route = p.Route
			}
			if entry.BuildHash == "" {
				entry.BuildHash = p.BuildHash
			}
			tr.logClientEntry(r.Context(), entry)
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
	}
}

// --- HTTP & RPC instrumentation middleware ---

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (sr *statusRecorder) WriteHeader(code int) {
	if !sr.wroteHeader {
		sr.status = code
		sr.wroteHeader = true
	}
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(p []byte) (int, error) {
	if !sr.wroteHeader {
		sr.status = http.StatusOK
		sr.wroteHeader = true
	}
	return sr.ResponseWriter.Write(p)
}

func (sr *statusRecorder) Flush() {
	if fl, ok := sr.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (sr *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := sr.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

// Unwrap allows http.NewResponseController to access Flush and SetWriteDeadline
// on the underlying ResponseWriter during streaming SSR.
func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

func (tr *telemetryRuntime) normalizeRoute(p string) string {
	switch {
	case strings.HasPrefix(p, "/_fw/assets/"):
		return "/_fw/assets/*"
	case strings.HasPrefix(p, "/_fw/rpc/"):
		return p
	default:
		return p
	}
}

func (tr *telemetryRuntime) recordRequest(method, route string, status int, start, end time.Time, traceParent string) {
	dur := end.Sub(start).Seconds()
	if dur < 0 {
		dur = 0
	}
	statusStr := strconv.Itoa(status)
	tr.httpReqs.inc(encodeLabels("method", method, "route", route, "status", statusStr))
	tr.httpDur.observe(encodeLabels("method", method, "route", route), dur)

	var isRPC bool
	var rpcProc string
	if strings.HasPrefix(route, "/_fw/rpc/") {
		isRPC = true
		rpcProc = strings.TrimPrefix(route, "/_fw/rpc/")
		tr.rpcCalls.inc(encodeLabels("procedure", rpcProc, "status", statusStr))
		tr.rpcDur.observe(encodeLabels("procedure", rpcProc), dur)
	}

	if tr.exporter != nil {
		traceID, parentID := parseTraceParent(traceParent)
		if traceID == "" {
			traceID = randomHex(16)
		}
		spanID := randomHex(8)
		attrs := []otlpAttribute{
			otlpStrAttr("http.method", method),
			otlpStrAttr("http.route", route),
			otlpIntAttr("http.status_code", int64(status)),
		}
		spanName := method + " " + route
		if isRPC {
			attrs = append(attrs,
				otlpStrAttr("rpc.system", "fw"),
				otlpStrAttr("rpc.method", rpcProc),
			)
		}
		statusCode := 1 // STATUS_CODE_OK
		if status >= 500 {
			statusCode = 2 // STATUS_CODE_ERROR
		}
		tr.exporter.enqueue(otlpSpan{
			TraceID:           traceID,
			SpanID:            spanID,
			ParentSpanID:      parentID,
			Name:              spanName,
			Kind:              2, // SPAN_KIND_SERVER
			StartTimeUnixNano: strconv.FormatInt(start.UnixNano(), 10),
			EndTimeUnixNano:   strconv.FormatInt(end.UnixNano(), 10),
			Attributes:        attrs,
			Status:            otlpStatus{Code: statusCode},
		})
	}
}

func (tr *telemetryRuntime) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if tr.cfg.metricsPath != "" && p == tr.cfg.metricsPath {
			tr.renderPrometheus(w)
			return
		}
		if tr.cfg.ingestPath != "" && p == tr.cfg.ingestPath {
			tr.handleIngest(w, r)
			return
		}

		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		end := time.Now()
		tr.recordRequest(r.Method, tr.normalizeRoute(p), rec.status, start, end, r.Header.Get("Traceparent"))
	})
}

// --- Async OTLP/HTTP JSON Exporter ---

type otlpTracesPayload struct {
	ResourceSpans []otlpResourceSpan `json:"resourceSpans"`
}

type otlpResourceSpan struct {
	Resource   otlpResource    `json:"resource"`
	ScopeSpans []otlpScopeSpan `json:"scopeSpans"`
}

type otlpResource struct {
	Attributes []otlpAttribute `json:"attributes"`
}

type otlpScopeSpan struct {
	Scope otlpScope  `json:"scope"`
	Spans []otlpSpan `json:"spans"`
}

type otlpScope struct {
	Name string `json:"name"`
}

type otlpSpan struct {
	TraceID           string          `json:"traceId"`
	SpanID            string          `json:"spanId"`
	ParentSpanID      string          `json:"parentSpanId,omitempty"`
	Name              string          `json:"name"`
	Kind              int             `json:"kind"`
	StartTimeUnixNano string          `json:"startTimeUnixNano"`
	EndTimeUnixNano   string          `json:"endTimeUnixNano"`
	Attributes        []otlpAttribute `json:"attributes,omitempty"`
	Status            otlpStatus      `json:"status"`
}

type otlpAttribute struct {
	Key   string       `json:"key"`
	Value otlpAnyValue `json:"value"`
}

type otlpAnyValue struct {
	StringValue *string `json:"stringValue,omitempty"`
	IntValue    *string `json:"intValue,omitempty"`
}

type otlpStatus struct {
	Code int `json:"code"`
}

func otlpStrAttr(k, v string) otlpAttribute {
	return otlpAttribute{Key: k, Value: otlpAnyValue{StringValue: &v}}
}

func otlpIntAttr(k string, v int64) otlpAttribute {
	s := strconv.FormatInt(v, 10)
	return otlpAttribute{Key: k, Value: otlpAnyValue{IntValue: &s}}
}

func otlpTracesURL(endpoint string) string {
	ep := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if ep == "" {
		return ""
	}
	if strings.HasSuffix(ep, "/v1/traces") {
		return ep
	}
	return ep + "/v1/traces"
}

type otlpExporter struct {
	url         string
	serviceName string
	buildHash   string
	client      *http.Client

	ch        chan otlpSpan
	flushCh   chan chan error
	stopCh    chan struct{}
	doneCh    chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool
	dropped   atomic.Uint64
}

func newOTLPExporter(url, serviceName, buildHash string, hc *http.Client) *otlpExporter {
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	if serviceName == "" {
		serviceName = defaultServiceName
	}
	e := &otlpExporter{
		url:         url,
		serviceName: serviceName,
		buildHash:   buildHash,
		client:      hc,
		ch:          make(chan otlpSpan, otlpQueueCapacity),
		flushCh:     make(chan chan error, 8),
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}
	go e.run()
	return e
}

func (e *otlpExporter) enqueue(sp otlpSpan) {
	if e == nil || e.closed.Load() {
		return
	}
	select {
	case e.ch <- sp:
	default:
		// Drop oldest to avoid stalling request latency.
		select {
		case <-e.ch:
			e.dropped.Add(1)
		default:
		}
		select {
		case e.ch <- sp:
		default:
			e.dropped.Add(1)
		}
	}
}

func (e *otlpExporter) run() {
	defer close(e.doneCh)
	ticker := time.NewTicker(otlpFlushInterval)
	defer ticker.Stop()

	batch := make([]otlpSpan, 0, otlpBatchMax)
	drainAndSend := func() error {
		for {
			select {
			case sp := <-e.ch:
				batch = append(batch, sp)
				if len(batch) >= otlpBatchMax {
					if err := e.sendBatch(batch); err != nil {
						batch = batch[:0]
						return err
					}
					batch = batch[:0]
				}
			default:
				if len(batch) > 0 {
					err := e.sendBatch(batch)
					batch = batch[:0]
					return err
				}
				return nil
			}
		}
	}

	for {
		select {
		case sp := <-e.ch:
			batch = append(batch, sp)
			if len(batch) >= otlpBatchMax {
				_ = e.sendBatch(batch)
				batch = batch[:0]
			}
		case <-ticker.C:
			if len(batch) > 0 {
				_ = e.sendBatch(batch)
				batch = batch[:0]
			}
		case reply := <-e.flushCh:
			reply <- drainAndSend()
		case <-e.stopCh:
			_ = drainAndSend()
			return
		}
	}
}

func (e *otlpExporter) sendBatch(spans []otlpSpan) error {
	if len(spans) == 0 {
		return nil
	}
	resAttrs := []otlpAttribute{
		otlpStrAttr("service.name", e.serviceName),
	}
	if e.buildHash != "" {
		resAttrs = append(resAttrs, otlpStrAttr("service.version", e.buildHash))
	}
	payload := otlpTracesPayload{
		ResourceSpans: []otlpResourceSpan{
			{
				Resource: otlpResource{Attributes: resAttrs},
				ScopeSpans: []otlpScopeSpan{
					{
						Scope: otlpScope{Name: "gowebframewerks/app"},
						Spans: spans,
					},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, e.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return errcode.New(errcode.RPCInternal, "otlp export failed: "+resp.Status, nil)
	}
	return nil
}

func (e *otlpExporter) close(ctx context.Context) error {
	if e == nil {
		return nil
	}
	e.closeOnce.Do(func() {
		e.closed.Store(true)
		close(e.stopCh)
	})
	select {
	case <-e.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// parseTraceParent extracts traceID and parentSpanID from a W3C traceparent
// header ("00-<32hex>-<16hex>-<2hex>").
func parseTraceParent(hdr string) (traceID, parentSpanID string) {
	hdr = strings.TrimSpace(hdr)
	if len(hdr) < 55 {
		return "", ""
	}
	parts := strings.Split(hdr, "-")
	if len(parts) != 4 || len(parts[1]) != 32 || len(parts[2]) != 16 {
		return "", ""
	}
	if !isLowerHex(parts[1]) || !isLowerHex(parts[2]) {
		return "", ""
	}
	return parts[1], parts[2]
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
