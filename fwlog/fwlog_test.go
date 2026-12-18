package fwlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/slogtest"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type batchEnvelope struct {
	Type    string           `json:"type"`
	Records []map[string]any `json:"records"`
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

type captureTransport struct {
	mu       sync.Mutex
	batches  []batchEnvelope
	endpoint string
	err      error
}

func (c *captureTransport) send(endpoint string, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.endpoint = endpoint
	if c.err != nil {
		return c.err
	}
	var env batchEnvelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return fmt.Errorf("invalid batch json %q: %w", string(payload), err)
	}
	c.batches = append(c.batches, env)
	return nil
}

func (c *captureTransport) snapshot() []batchEnvelope {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]batchEnvelope, len(c.batches))
	copy(out, c.batches)
	return out
}

func (c *captureTransport) totalRecords() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, b := range c.batches {
		n += len(b.Records)
	}
	return n
}

func TestSlogHandlerConformance(t *testing.T) {
	var buf syncBuffer
	err := slogtest.TestHandler(
		NewBrowserHandler(context.Background(), Options{
			Console: true,
			Writer:  &buf,
		}),
		func() []map[string]any {
			raw := strings.TrimSpace(buf.String())
			if raw == "" {
				return nil
			}
			var out []map[string]any
			for _, line := range strings.Split(raw, "\n") {
				var m map[string]any
				if err := json.Unmarshal([]byte(line), &m); err != nil {
					t.Fatalf("unmarshal record line %q: %v", line, err)
				}
				out = append(out, m)
			}
			return out
		},
	)
	if err != nil {
		t.Fatalf("slogtest.TestHandler failed: %v\noutput:\n%s", err, buf.String())
	}
}

func TestDynamicLevelAndReactiveSignal(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	var lv slog.LevelVar
	lv.Set(slog.LevelWarn)

	var buf syncBuffer
	h := NewBrowserHandler(ctx, Options{
		Level:   &lv,
		Console: true,
		Writer:  &buf,
	})
	logger := slog.New(h)

	var observed []slog.Level
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = append(observed, h.LevelSignal().Get(tr))
	})

	if got, want := h.Level(), slog.LevelWarn; got != want {
		t.Fatalf("initial Level() = %v, want %v", got, want)
	}
	if h.Enabled(ctx, slog.LevelInfo) {
		t.Fatal("Enabled(Info) = true, want false")
	}
	if !h.Enabled(ctx, slog.LevelWarn) {
		t.Fatal("Enabled(Warn) = false, want true")
	}

	logger.Info("dropped")
	if buf.String() != "" {
		t.Fatalf("info log should be suppressed, got %q", buf.String())
	}

	// SetLevel updates both LevelVar and reactive LevelSignal.
	h.SetLevel(slog.LevelDebug)
	if got, want := lv.Level(), slog.LevelDebug; got != want {
		t.Fatalf("LevelVar after SetLevel = %v, want %v", got, want)
	}
	if got, want := h.LevelSignal().Peek(), slog.LevelDebug; got != want {
		t.Fatalf("LevelSignal after SetLevel = %v, want %v", got, want)
	}
	logger.Debug("now visible")
	if !strings.Contains(buf.String(), "now visible") {
		t.Fatalf("expected debug log after SetLevel, got %q", buf.String())
	}

	// Direct mutation of LevelSignal propagates back into LevelVar/Enabled.
	h.LevelSignal().Set(slog.LevelError)
	if got, want := h.Level(), slog.LevelError; got != want {
		t.Fatalf("Level() after signal Set = %v, want %v", got, want)
	}
	if h.Enabled(ctx, slog.LevelWarn) {
		t.Fatal("Enabled(Warn) = true after signal Set(Error), want false")
	}

	// Direct mutation of external LevelVar takes effect immediately.
	lv.Set(slog.LevelInfo)
	if !h.Enabled(ctx, slog.LevelInfo) {
		t.Fatal("Enabled(Info) = false after LevelVar.Set(Info), want true")
	}

	if len(observed) != 3 || observed[0] != slog.LevelWarn || observed[1] != slog.LevelDebug || observed[2] != slog.LevelError {
		t.Fatalf("observed signal levels = %v, want [WARN DEBUG ERROR]", observed)
	}

	// Cloned handlers share the same level state.
	child := logger.With("k", "v").WithGroup("grp")
	lv.Set(slog.LevelError)
	if child.Enabled(ctx, slog.LevelWarn) {
		t.Fatal("child handler Enabled(Warn) = true, want false")
	}
}

func TestBatchLevelFilteringAndCorrelation(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	var consoleBuf syncBuffer
	var tr captureTransport
	route := "/dashboard"

	var lv slog.LevelVar
	lv.Set(slog.LevelDebug)
	logger := NewLogger(ctx, Options{
		Level:     &lv,
		Endpoint:  "/_fw/telemetry",
		BuildHash: "build-abc123",
		RequestID: "req-42",
		SessionID: "sess-99",
		RouteFn:   func() string { return route },
		Transport: tr.send,
		Console:   true,
		Writer:    &consoleBuf,
		MaxBatch:  20,
	})

	logger.Debug("debug-msg")
	logger.Info("info-msg")
	logger.Warn("warn-msg", "code", 408)
	route = "/settings"
	logger.WithGroup("http").Error("error-msg", "status", 500)

	// Console should have all 4 records.
	consoleLines := strings.Split(strings.TrimSpace(consoleBuf.String()), "\n")
	if got, want := len(consoleLines), 4; got != want {
		t.Fatalf("console line count = %d, want %d\noutput:\n%s", got, want, consoleBuf.String())
	}

	// Flush explicitly to inspect batched records.
	h := logger.Handler().(*BrowserHandler)
	if err := h.Flush(); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}

	batches := tr.snapshot()
	if got, want := len(batches), 1; got != want {
		t.Fatalf("batch count = %d, want %d", got, want)
	}
	if got, want := tr.endpoint, "/_fw/telemetry"; got != want {
		t.Fatalf("endpoint = %q, want %q", got, want)
	}
	if got, want := batches[0].Type, "logs"; got != want {
		t.Fatalf("batch type = %q, want %q", got, want)
	}
	if got, want := len(batches[0].Records), 2; got != want {
		t.Fatalf("batched record count = %d, want %d (only warn/error)", got, want)
	}

	r0 := batches[0].Records[0]
	if r0["msg"] != "warn-msg" || r0["level"] != "WARN" {
		t.Fatalf("unexpected first record: %#v", r0)
	}
	if r0["requestId"] != "req-42" || r0["sessionId"] != "sess-99" || r0["buildHash"] != "build-abc123" || r0["route"] != "/dashboard" {
		t.Fatalf("missing correlation on first record: %#v", r0)
	}

	r1 := batches[0].Records[1]
	if r1["msg"] != "error-msg" || r1["level"] != "ERROR" {
		t.Fatalf("unexpected second record: %#v", r1)
	}
	// Correlation stays top-level even when WithGroup is active.
	if r1["requestId"] != "req-42" || r1["sessionId"] != "sess-99" || r1["buildHash"] != "build-abc123" || r1["route"] != "/settings" {
		t.Fatalf("missing correlation on grouped record: %#v", r1)
	}
	grp, ok := r1["http"].(map[string]any)
	if !ok || grp["status"] != float64(500) {
		t.Fatalf("expected grouped attr http.status=500, got %#v", r1["http"])
	}
}

func TestExplicitBatchLevelOverrides(t *testing.T) {
	tests := []struct {
		name       string
		batchLevel slog.Level
		wantCount  int
	}{
		{name: "debug batches all", batchLevel: slog.LevelDebug, wantCount: 4},
		{name: "default zero uses warn", batchLevel: 0, wantCount: 2},
		{name: "error batches only error", batchLevel: slog.LevelError, wantCount: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var lv slog.LevelVar
			lv.Set(slog.LevelDebug)
			var tr captureTransport
			h := NewBrowserHandler(context.Background(), Options{
				Level:      &lv,
				BatchLevel: tc.batchLevel,
				Transport:  tr.send,
			})
			logger := slog.New(h)
			logger.Debug("d")
			logger.Info("i")
			logger.Warn("w")
			logger.Error("e")
			if err := h.Flush(); err != nil {
				t.Fatalf("Flush() error = %v", err)
			}
			if got := tr.totalRecords(); got != tc.wantCount {
				t.Fatalf("batched records = %d, want %d", got, tc.wantCount)
			}
			_ = h.Close()
		})
	}
}

func TestMaxBatchImmediateFlush(t *testing.T) {
	var tr captureTransport
	h := NewBrowserHandler(context.Background(), Options{
		Endpoint:      "/_fw/telemetry",
		MaxBatch:      3,
		FlushInterval: time.Hour,
		Transport:     tr.send,
	})
	t.Cleanup(func() { _ = h.Close() })

	logger := slog.New(h)
	logger.Warn("one")
	logger.Warn("two")
	if got := tr.totalRecords(); got != 0 {
		t.Fatalf("records flushed before MaxBatch = %d, want 0", got)
	}

	logger.Error("three")
	if got := tr.totalRecords(); got != 3 {
		t.Fatalf("records flushed at MaxBatch = %d, want 3", got)
	}

	logger.Warn("four")
	if got := tr.totalRecords(); got != 3 {
		t.Fatalf("records flushed after 4th log = %d, want 3", got)
	}
}

func TestFlushIntervalPeriodicFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		var tr captureTransport
		h := NewBrowserHandler(ctx, Options{
			Endpoint:      "/_fw/telemetry",
			MaxBatch:      20,
			FlushInterval: 5 * time.Second,
			Transport:     tr.send,
		})
		logger := slog.New(h)

		logger.Warn("first")
		synctest.Wait()
		if got := tr.totalRecords(); got != 0 {
			t.Fatalf("flushed early at t=0: got %d, want 0", got)
		}

		time.Sleep(4 * time.Second)
		synctest.Wait()
		if got := tr.totalRecords(); got != 0 {
			t.Fatalf("flushed early at t=4s: got %d, want 0", got)
		}

		time.Sleep(1 * time.Second)
		synctest.Wait()
		if got := tr.totalRecords(); got != 1 {
			t.Fatalf("records after first FlushInterval = %d, want 1", got)
		}

		// Second interval starts lazily on the next buffered record.
		logger.Error("second")
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if got := tr.totalRecords(); got != 2 {
			t.Fatalf("records after second FlushInterval = %d, want 2", got)
		}

		if err := h.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	})
}

func TestOwnerDisposeFlushesAndCleansUpTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		var calls atomic.Int32
		var tr captureTransport
		h := NewBrowserHandler(ctx, Options{
			Endpoint:      "/_fw/telemetry",
			MaxBatch:      20,
			FlushInterval: 5 * time.Second,
			Transport: func(endpoint string, payload []byte) error {
				calls.Add(1)
				return tr.send(endpoint, payload)
			},
		})
		logger := slog.New(h)
		logger.Warn("before-dispose")

		// Disposing the owner must immediately flush and cancel the pending timer.
		owner.Dispose()
		synctest.Wait()

		if got := tr.totalRecords(); got != 1 {
			t.Fatalf("records flushed on owner.Dispose() = %d, want 1", got)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("transport calls after Dispose = %d, want 1", got)
		}

		// Post-dispose logs must not re-arm timers or enqueue records.
		logger.Error("after-dispose")
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if got := calls.Load(); got != 1 {
			t.Fatalf("transport calls after post-dispose wait = %d, want 1", got)
		}

		// Close is idempotent.
		if err := h.Close(); err != nil {
			t.Fatalf("second Close() error = %v", err)
		}
	})
}

func TestContextCancelFlushesAndCleansUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var tr captureTransport
		logger := NewLogger(ctx, Options{
			Endpoint:      "/_fw/telemetry",
			FlushInterval: 30 * time.Second,
			Transport:     tr.send,
		})
		logger.Error("shutdown-error")

		cancel()
		synctest.Wait()

		if got := tr.totalRecords(); got != 1 {
			t.Fatalf("records flushed on ctx.Done() = %d, want 1", got)
		}
	})
}

func TestAlreadyDisposedOwnerSkipsTimers(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	owner.Dispose()

	var tr captureTransport
	h := NewBrowserHandler(ctx, Options{
		Endpoint:  "/_fw/telemetry",
		Transport: tr.send,
	})
	slog.New(h).Error("ignored")
	if got := tr.totalRecords(); got != 0 {
		t.Fatalf("records queued on disposed owner = %d, want 0", got)
	}
}

func TestFlushAndCloseReturnTransportError(t *testing.T) {
	wantErr := errors.New("network down")
	var tr captureTransport
	tr.err = wantErr

	h := NewBrowserHandler(context.Background(), Options{
		Endpoint:  "/_fw/telemetry",
		Transport: tr.send,
	})
	slog.New(h).Warn("msg1")
	if err := h.Flush(); !errors.Is(err, wantErr) {
		t.Fatalf("Flush() error = %v, want %v", err, wantErr)
	}

	slog.New(h).Warn("msg2")
	if err := h.Close(); !errors.Is(err, wantErr) {
		t.Fatalf("Close() error = %v", err)
	}
}

func TestRecordEncodingEdgeCases(t *testing.T) {
	var buf syncBuffer
	h := NewBrowserHandler(context.Background(), Options{
		Console: true,
		Writer:  &buf,
	})

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	rec := slog.NewRecord(now, slog.LevelWarn, "quote \" slash \\ nl \n tab \t ctrl \x01", 0)
	rec.AddAttrs(
		slog.String("str", "ok"),
		slog.Int64("i64", -42),
		slog.Uint64("u64", 42),
		slog.Float64("f64", 3.5),
		slog.Float64("nan", math.NaN()),
		slog.Float64("inf", math.Inf(1)),
		slog.Bool("flag", true),
		slog.Duration("dur", 1500*time.Millisecond),
		slog.Time("ts", now),
		slog.Any("err", errors.New("boom")),
		slog.Any("nil", nil),
		slog.Group("empty"),
		slog.Group("", slog.String("inlined", "yes")),
		slog.Group("outer", slog.Group("inner", slog.Int("deep", 7))),
	)
	if err := h.Handle(context.Background(), rec); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal([]byte(buf.String()), &got); err != nil {
		t.Fatalf("invalid json %q: %v", buf.String(), err)
	}
	if got["inlined"] != "yes" {
		t.Fatalf("inlined = %v, want yes", got["inlined"])
	}
	if _, exists := got["empty"]; exists {
		t.Fatalf("empty group should be omitted, got %#v", got["empty"])
	}
	outer, ok := got["outer"].(map[string]any)
	if !ok {
		t.Fatalf("outer group missing: %#v", got["outer"])
	}
	inner, ok := outer["inner"].(map[string]any)
	if !ok || inner["deep"] != float64(7) {
		t.Fatalf("outer.inner.deep = %#v, want 7", outer["inner"])
	}
	if got["err"] != "boom" || got["nan"] != "NaN" || got["inf"] != "+Inf" {
		t.Fatalf("unexpected encoded special values: %#v", got)
	}
}

func TestDefaultLevelMatchesBuildTag(t *testing.T) {
	h := NewBrowserHandler(context.Background(), Options{})
	t.Cleanup(func() { _ = h.Close() })

	want := slog.LevelDebug
	if isProduction {
		want = slog.LevelInfo
	}
	if got := h.Level(); got != want {
		t.Fatalf("default Level() = %v, want %v (isProduction=%v)", got, want, isProduction)
	}
}

func TestNilContextAndNilHandlerSafety(t *testing.T) {
	var nilH *BrowserHandler
	if nilH.Enabled(context.Background(), slog.LevelError) {
		t.Fatal("nil handler Enabled() = true, want false")
	}
	if err := nilH.Handle(context.Background(), slog.Record{}); err != nil {
		t.Fatalf("nil handler Handle() error = %v", err)
	}
	if nilH.LevelSignal() != nil {
		t.Fatal("nil handler LevelSignal() != nil")
	}
	if got := nilH.Level(); got != slog.LevelInfo {
		t.Fatalf("nil handler Level() = %v, want INFO", got)
	}
	nilH.SetLevel(slog.LevelDebug)
	if err := nilH.Flush(); err != nil {
		t.Fatalf("nil handler Flush() error = %v", err)
	}
	if err := nilH.Close(); err != nil {
		t.Fatalf("nil handler Close() error = %v", err)
	}

	h := NewBrowserHandler(nil, Options{})
	t.Cleanup(func() { _ = h.Close() })
	if h.WithGroup("") != h {
		t.Fatal("WithGroup(\"\") should return same handler")
	}
	if h.WithAttrs(nil) != h {
		t.Fatal("WithAttrs(nil) should return same handler")
	}
}

func TestGroupNestedAroundSiblingAttr(t *testing.T) {
	var buf syncBuffer
	h := NewBrowserHandler(context.Background(), Options{
		Console: true,
		Writer:  &buf,
	})
	logger := slog.New(h).WithGroup("g")
	logger.Warn("nested",
		slog.Group("x", slog.String("y", "1")),
		slog.String("z", "2"),
	)

	var got map[string]any
	if err := json.Unmarshal([]byte(buf.String()), &got); err != nil {
		t.Fatalf("invalid json %q: %v", buf.String(), err)
	}
	g, ok := got["g"].(map[string]any)
	if !ok {
		t.Fatalf("missing group g: %#v", got)
	}
	x, ok := g["x"].(map[string]any)
	if !ok || x["y"] != "1" {
		t.Fatalf("g.x.y = %#v, want 1", g["x"])
	}
	if g["z"] != "2" {
		t.Fatalf("g.z = %#v, want 2 (group g must remain open after x)", g["z"])
	}
}

func TestParseLevelString(t *testing.T) {
	tests := []struct {
		in   string
		want slog.Level
		ok   bool
	}{
		{"debug", slog.LevelDebug, true},
		{" DEBUG ", slog.LevelDebug, true},
		{"info", slog.LevelInfo, true},
		{"warn", slog.LevelWarn, true},
		{"warning", slog.LevelWarn, true},
		{"ERROR", slog.LevelError, true},
		{"trace", 0, false},
		{"", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			got, ok := parseLevelString(tc.in)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("parseLevelString(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestDefaultOptions(t *testing.T) {
	opts := DefaultOptions()
	if !opts.Console {
		t.Fatal("DefaultOptions().Console = false, want true")
	}
	if opts.BatchLevel != slog.LevelWarn {
		t.Fatalf("DefaultOptions().BatchLevel = %v, want %v", opts.BatchLevel, slog.LevelWarn)
	}
	if opts.MaxBatch != 20 {
		t.Fatalf("DefaultOptions().MaxBatch = %d, want 20", opts.MaxBatch)
	}
	if opts.FlushInterval != 5*time.Second {
		t.Fatalf("DefaultOptions().FlushInterval = %v, want 5s", opts.FlushInterval)
	}
}

func TestNativeDefaultTransport(t *testing.T) {
	var received []byte
	var gotCT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		received, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	if err := defaultTransport("/_fw/telemetry", []byte(`{}`)); err != nil {
		t.Fatalf("relative endpoint should no-op, got error: %v", err)
	}
	if err := defaultTransport(srv.URL, []byte(`{"type":"logs","records":[]}`)); err != nil {
		t.Fatalf("defaultTransport POST error = %v", err)
	}
	if gotCT != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", gotCT)
	}
	if string(received) != `{"type":"logs","records":[]}` {
		t.Fatalf("body = %q, want {\"type\":\"logs\",\"records\":[]}", string(received))
	}

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(errSrv.Close)
	if err := defaultTransport(errSrv.URL, []byte(`{}`)); err == nil {
		t.Fatal("expected error for HTTP 500 response, got nil")
	}
}

func TestConcurrentLoggingSafety(t *testing.T) {
	var consoleBuf syncBuffer
	var tr captureTransport
	h := NewBrowserHandler(context.Background(), Options{
		Endpoint:      "/_fw/telemetry",
		MaxBatch:      5,
		FlushInterval: time.Minute,
		Transport:     tr.send,
		Console:       true,
		Writer:        &consoleBuf,
	})
	logger := slog.New(h)

	var wg sync.WaitGroup
	const goroutines = 8
	const perG = 25
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perG; i++ {
				logger.Warn("concurrent", "g", id, "i", i)
			}
		}(g)
	}
	wg.Wait()
	if err := h.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if got, want := tr.totalRecords(), goroutines*perG; got != want {
		t.Fatalf("total batched records = %d, want %d", got, want)
	}
}

func TestRedactStringPatterns(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "bearer token",
			in:   "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig failed",
			want: "Authorization: Bearer [REDACTED] failed",
		},
		{
			name: "bearer lowercase",
			in:   "sent bearer tok_1234567890",
			want: "sent bearer [REDACTED]",
		},
		{
			name: "basic token",
			in:   "Authorization: Basic dXNlcjpwYXNz",
			want: "Authorization: Basic [REDACTED]",
		},
		{
			name: "basic lowercase in header",
			in:   "auth: basic secret123",
			want: "auth: basic [REDACTED]",
		},
		{
			name: "basic prose preserved",
			in:   "using basic auth mode for demo",
			want: "using basic auth mode for demo",
		},
		{
			name: "bearing prose preserved",
			in:   "bearing heavy load right now",
			want: "bearing heavy load right now",
		},
		{
			name: "sk- key",
			in:   "openai key sk-proj-abc123def456 rejected",
			want: "openai key [REDACTED] rejected",
		},
		{
			name: "sk_ key",
			in:   "stripe key=sk_live_51ABC123xyz",
			want: "stripe key=[REDACTED]",
		},
		{
			name: "rk_ key",
			in:   "restricted rk_test_99887766",
			want: "restricted [REDACTED]",
		},
		{
			name: "pk_live_ key",
			in:   "pub pk_live_abcDEF123456",
			want: "pub [REDACTED]",
		},
		{
			name: "whsec_ key",
			in:   "webhook whsec_1234567890abcdef",
			want: "webhook [REDACTED]",
		},
		{
			name: "xoxb- token",
			in:   "slack xoxb-12345-67890-abcdef",
			want: "slack [REDACTED]",
		},
		{
			name: "xoxa- token",
			in:   "slack app xoxa-12345-abcdef",
			want: "slack app [REDACTED]",
		},
		{
			name: "glpat- token",
			in:   "gitlab glpat-abcdef1234567890",
			want: "gitlab [REDACTED]",
		},
		{
			name: "ghp_ token",
			in:   "github ghp_0123456789abcdefghij",
			want: "github [REDACTED]",
		},
		{
			name: "AKIA key",
			in:   "aws AKIAIOSFODNN7EXAMPLE leaked",
			want: "aws [REDACTED] leaked",
		},
		{
			name: "ASIA key",
			in:   "sts ASIAIOSFODNN7EXAMPLE",
			want: "sts [REDACTED]",
		},
		{
			name: "AIza key",
			in:   "gcp AIzaSyD1234567890abcdef",
			want: "gcp [REDACTED]",
		},
		{
			name: "url query params scrubbed",
			in:   "GET https://example.com/cb?token=tok1&api_key=ak2&code=cd3&password=pw4&secret=sc5&key=ky6&access_token=at7&state=ok#frag",
			want: "GET https://example.com/cb?token=[REDACTED]&api_key=[REDACTED]&code=[REDACTED]&password=[REDACTED]&secret=[REDACTED]&key=[REDACTED]&access_token=[REDACTED]&state=ok#frag",
		},
		{
			name: "false positive boundaries preserved",
			in:   "disk-usage task_done dark_mode ask-help",
			want: "disk-usage task_done dark_mode ask-help",
		},
		{
			name: "already redacted idempotent",
			in:   "Bearer [REDACTED] https://example.com?token=[REDACTED]",
			want: "Bearer [REDACTED] https://example.com?token=[REDACTED]",
		},
		{
			name: "clean text unchanged",
			in:   "rendered dashboard in 4.2ms",
			want: "rendered dashboard in 4.2ms",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := redactString(tc.in); got != tc.want {
				t.Fatalf("redactString(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestHandlerRedactionByDefaultAndCorrelationPreserved(t *testing.T) {
	var consoleBuf syncBuffer
	var tr captureTransport

	logger := NewLogger(context.Background(), Options{
		Endpoint:  "/_fw/telemetry",
		RequestID: "req-corr-123",
		SessionID: "sess-corr-456",
		BuildHash: "build-deadbeef",
		RouteFn:   func() string { return "/account/settings" },
		Transport: tr.send,
		Console:   true,
		Writer:    &consoleBuf,
		MaxBatch:  10,
	})

	logger.With("api_key", "super-secret-api-key", "service", "billing").
		WithGroup("req").
		Error("failed auth Bearer eyJSECRET123 using sk-proj-999999",
			"password", "hunter2",
			"PASSWD", "oldpass",
			"client_secret", "shh",
			"authToken", "tok-val",
			"apikey", "ak-val",
			"Authorization", "Basic dXNlcjpwYXNz",
			"cookie", "sid=secretcookie",
			"Set-Cookie", "sid=newsecret",
			"session_id", "raw-sid-attr",
			"credit_card", "4111-1111-1111-1111",
			"ssn", 123456789,
			"url", "https://api.example.com/hook?code=oauth123&access_token=at999&page=2",
			"err", errors.New("upstream rejected ghp_secretToken1234"),
			"status", 401,
			slog.Group("nested",
				slog.String("my_secret_field", "nested-secret"),
				slog.String("note", "ok with AIzaSySecretKey123"),
				slog.String("plain", "visible"),
			),
			slog.Group("cookieJar",
				slog.String("raw", "must-redact"),
			),
		)

	h := logger.Handler().(*BrowserHandler)
	if err := h.Flush(); err != nil {
		t.Fatalf("Flush() error = %v", err)
	}

	rawConsole := consoleBuf.String()
	batches := tr.snapshot()
	if len(batches) != 1 || len(batches[0].Records) != 1 {
		t.Fatalf("expected 1 batch with 1 record, got %#v", batches)
	}
	rec := batches[0].Records[0]
	rawWire, _ := json.Marshal(rec)

	// No secret material may appear in either console or wire output.
	secrets := []string{
		"super-secret-api-key",
		"eyJSECRET123",
		"sk-proj-999999",
		"hunter2",
		"oldpass",
		"shh",
		"tok-val",
		"ak-val",
		"dXNlcjpwYXNz",
		"secretcookie",
		"newsecret",
		"raw-sid-attr",
		"4111-1111-1111-1111",
		"123456789",
		"oauth123",
		"at999",
		"ghp_secretToken1234",
		"nested-secret",
		"AIzaSySecretKey123",
		"must-redact",
	}
	for _, s := range secrets {
		if strings.Contains(string(rawWire), s) {
			t.Fatalf("secret %q leaked into wire payload: %s", s, string(rawWire))
		}
		if strings.Contains(rawConsole, s) {
			t.Fatalf("secret %q leaked into console output: %s", s, rawConsole)
		}
	}

	// Correlation IDs and non-sensitive fields must remain intact.
	if rec["requestId"] != "req-corr-123" || rec["sessionId"] != "sess-corr-456" ||
		rec["buildHash"] != "build-deadbeef" || rec["route"] != "/account/settings" {
		t.Fatalf("correlation fields altered or redacted: %#v", rec)
	}
	if rec["service"] != "billing" {
		t.Fatalf("service = %v, want billing", rec["service"])
	}
	if rec["api_key"] != "[REDACTED]" {
		t.Fatalf("api_key = %v, want [REDACTED]", rec["api_key"])
	}

	reqGroup := rec["req"].(map[string]any)
	if reqGroup["status"] != float64(401) {
		t.Fatalf("req.status = %v, want 401", reqGroup["status"])
	}
	if reqGroup["password"] != "[REDACTED]" || reqGroup["ssn"] != "[REDACTED]" || reqGroup["session_id"] != "[REDACTED]" {
		t.Fatalf("expected sensitive keys redacted in req group: %#v", reqGroup)
	}
	if reqGroup["url"] != "https://api.example.com/hook?code=[REDACTED]&access_token=[REDACTED]&page=2" {
		t.Fatalf("req.url = %q, want query params redacted", reqGroup["url"])
	}
	nested := reqGroup["nested"].(map[string]any)
	if nested["my_secret_field"] != "[REDACTED]" || nested["note"] != "ok with [REDACTED]" || nested["plain"] != "visible" {
		t.Fatalf("unexpected nested group redaction: %#v", nested)
	}
	jar := reqGroup["cookieJar"].(map[string]any)
	if jar["raw"] != "[REDACTED]" {
		t.Fatalf("expected leaf inside sensitive group cookieJar redacted, got %#v", jar)
	}
}

func TestHandlerDisableRedactionOptOut(t *testing.T) {
	var buf syncBuffer
	logger := NewLogger(context.Background(), Options{
		Console:          true,
		Writer:           &buf,
		DisableRedaction: true,
	})
	logger.Warn("Bearer rawtoken123", "password", "rawpass")

	var got map[string]any
	if err := json.Unmarshal([]byte(buf.String()), &got); err != nil {
		t.Fatalf("invalid json %q: %v", buf.String(), err)
	}
	if got["msg"] != "Bearer rawtoken123" || got["password"] != "rawpass" {
		t.Fatalf("expected raw values with DisableRedaction=true, got %#v", got)
	}
}
