//go:build !js || !wasm

// These tests read Options.Writer, which is documented as "Ignored on Wasm" (fwlog/fwlog.go).

package fwlog

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/slogtest"
	"testing/synctest"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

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
