package app

import (
	"context"
	"sync/atomic"
	"time"
)

const (
	// HeaderFWRequestID carries the per-request correlation ID on SSR responses
	// and incoming HTTP requests.
	HeaderFWRequestID = "X-FW-Request-ID"

	defaultMetricsPath = "/_fw/metrics"
	defaultIngestPath  = "/_fw/telemetry"
	defaultServiceName = "gowebframewerks"
)

type requestIDContextKey struct{}

// WithRequestID returns a derived context carrying the correlation request ID.
func WithRequestID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDContextKey{}, id)
}

// RequestIDFromContext returns the correlation request ID stored in ctx, if any.
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if id, ok := ctx.Value(requestIDContextKey{}).(string); ok {
		return id
	}
	return ""
}

// TelemetryOption configures WithTelemetry.
type TelemetryOption interface {
	telemetryOption()
}

type telemetryOptFn func(*telemetryConfig)

func (f telemetryOptFn) telemetryOption() {}

// ClientCrashReport represents a client Wasm crash or unhandled error beacon
// delivered to the server telemetry ingest endpoint.
type ClientCrashReport struct {
	BuildHash         string
	Code              int
	Error             string
	Stack             string
	SymbolicatedStack string
	RequestID         string
	Route             string
	RecentActions     []string
	URL               string
	UserAgent         string
	ReceivedAt        time.Time
}

// WebVitalReport represents a Real-User Core Web Vital measurement delivered
// to the server telemetry ingest endpoint.
type WebVitalReport struct {
	Name       string
	Value      float64
	Rating     string
	BuildHash  string
	RequestID  string
	URL        string
	ReceivedAt time.Time
}

type telemetryConfig struct {
	endpoint      string
	metricsPath   string
	ingestPath    string
	serviceName   string
	symbolMapJSON []byte
	symbolMapFile string
	httpClient    any // *http.Client on native builds (keeps net/http out of js/wasm)
	onClientCrash func(ClientCrashReport)
	onWebVital    func(WebVitalReport)

	startClient func(a *App, ctx context.Context, buildHash string)
	sendCrash   func(a *App, err error)

	runtime atomic.Pointer[telemetryRuntime]
}

// WithTelemetry enables zero-dependency production telemetry on the App:
// Prometheus text exposition metrics (default "/_fw/metrics"), client Web Vitals
// and crash beacon ingestion (default "/_fw/telemetry"), and optional async
// OTLP/HTTP JSON span export when endpoint is non-empty.
func WithTelemetry(endpoint string, opts ...TelemetryOption) Option {
	return optionFunc(func(a *App) {
		cfg := &telemetryConfig{
			endpoint:    endpoint,
			metricsPath: defaultMetricsPath,
			ingestPath:  defaultIngestPath,
			serviceName: defaultServiceName,
		}
		for _, opt := range opts {
			if fn, ok := opt.(telemetryOptFn); ok && fn != nil {
				fn(cfg)
			}
		}
		attachClientTelemetry(cfg)
		a.telemetry = cfg
	})
}

// WithPrometheusMetrics sets the HTTP path serving Prometheus text exposition
// format metrics. Passing an empty string disables the metrics endpoint.
func WithPrometheusMetrics(path string) TelemetryOption {
	return telemetryOptFn(func(c *telemetryConfig) {
		c.metricsPath = path
	})
}

// WithTelemetryIngestPath sets the HTTP path accepting POST client Web Vitals
// and crash beacons. Passing an empty string disables beacon ingestion and
// omits the <meta name="fw-telemetry"> tag from SSR HTML.
func WithTelemetryIngestPath(path string) TelemetryOption {
	return telemetryOptFn(func(c *telemetryConfig) {
		c.ingestPath = path
	})
}

// WithServiceName sets the OpenTelemetry resource attribute service.name.
func WithServiceName(name string) TelemetryOption {
	return telemetryOptFn(func(c *telemetryConfig) {
		if name != "" {
			c.serviceName = name
		}
	})
}

// WithOnClientCrash registers a server callback invoked whenever a client
// crash beacon is ingested at the telemetry endpoint.
func WithOnClientCrash(fn func(ClientCrashReport)) TelemetryOption {
	return telemetryOptFn(func(c *telemetryConfig) {
		c.onClientCrash = fn
	})
}

// WithOnWebVital registers a server callback invoked whenever a client Web
// Vital beacon is ingested at the telemetry endpoint.
func WithOnWebVital(fn func(WebVitalReport)) TelemetryOption {
	return telemetryOptFn(func(c *telemetryConfig) {
		c.onWebVital = fn
	})
}

// WithSymbolMap configures a Binaryen symbol map JSON payload (matching the
// app.<hash>.sym.json format emitted by `fw release`) so the server
// automatically symbolicates wasm-function[N] frames in incoming crash beacons.
func WithSymbolMap(symJSON []byte) TelemetryOption {
	copied := append([]byte(nil), symJSON...)
	return telemetryOptFn(func(c *telemetryConfig) {
		c.symbolMapJSON = copied
	})
}
