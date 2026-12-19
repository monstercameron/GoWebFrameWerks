//go:build !js || !wasm

package app

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
	"time"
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
