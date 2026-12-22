//go:build !js || !wasm

package app

import (
	"net/http"
	"sync"
	"time"
)

const (
	defaultGateMaxInFlight   = 64
	defaultGateQueueTimeout  = 5 * time.Second
	defaultGateRetryAfterSec = 1

	defaultMicroCacheTTL          = 5 * time.Second
	defaultMicroCacheMaxEntries   = 256
	defaultMicroCacheMaxBodyBytes = 512 << 10 // 512 KiB

	defaultGzipMinBytes = 512

	headerFWCache = "X-FW-Cache"
)

// ConcurrencyGateConfig configures an SSR/HTTP concurrency cap and load shedder.
type ConcurrencyGateConfig struct {
	// MaxInFlight is the maximum number of requests executing concurrently.
	// Defaults to 64 when <= 0.
	MaxInFlight int
	// MaxQueue is the maximum number of excess requests allowed to wait for an
	// execution slot before shedding immediately with 503 Service Unavailable.
	// Zero disables queueing and sheds immediately once MaxInFlight is reached.
	MaxQueue int
	// QueueTimeout bounds how long a queued request waits for an execution slot.
	// Defaults to 5s when <= 0.
	QueueTimeout time.Duration
	// RetryAfterSec is the integer Retry-After header value emitted on 503 responses.
	// Defaults to 1 when <= 0.
	RetryAfterSec int
	// Exempt reports requests that bypass the gate. An exempt request takes no
	// execution slot, never queues and is never shed, so health probes and
	// /_fw/ assets stay reachable under load. It runs before the gate, with no
	// gate lock held.
	Exempt func(*http.Request) bool
	// OnShed serves the response for a request the gate rejects, in place of
	// the default plain-text 503. Retry-After and Cache-Control: no-store are
	// set first, and the handler may replace them. It runs with no gate lock or
	// slot held.
	OnShed http.Handler
	// OnShedFunc is called once for each rejected request, before the response
	// is written, for logging or metrics. It runs with no gate lock or slot held.
	OnShedFunc func(*http.Request)
}

type gateWaiter struct {
	ch      chan struct{}
	granted bool
}

// ConcurrencyGate bounds concurrent HTTP handler execution, queues bounded
// bursts up to QueueTimeout while honoring request cancellation, and sheds
// excess load with 503 Service Unavailable and Retry-After.
type ConcurrencyGate struct {
	maxInFlight   int
	maxQueue      int
	queueTimeout  time.Duration
	retryAfterSec int
	exempt        func(*http.Request) bool
	onShed        http.Handler
	onShedFunc    func(*http.Request)

	mu        sync.Mutex
	inFlight  int
	waiters   []*gateWaiter
	shedCount int64
}

// NewConcurrencyGate creates a ConcurrencyGate with normalized configuration defaults.
func NewConcurrencyGate(cfg ConcurrencyGateConfig) *ConcurrencyGate {
	if cfg.MaxInFlight <= 0 {
		cfg.MaxInFlight = defaultGateMaxInFlight
	}
	if cfg.MaxQueue < 0 {
		cfg.MaxQueue = 0
	}
	if cfg.QueueTimeout <= 0 {
		cfg.QueueTimeout = defaultGateQueueTimeout
	}
	if cfg.RetryAfterSec <= 0 {
		cfg.RetryAfterSec = defaultGateRetryAfterSec
	}
	return &ConcurrencyGate{
		maxInFlight:   cfg.MaxInFlight,
		maxQueue:      cfg.MaxQueue,
		queueTimeout:  cfg.QueueTimeout,
		retryAfterSec: cfg.RetryAfterSec,
		exempt:        cfg.Exempt,
		onShed:        cfg.OnShed,
		onShedFunc:    cfg.OnShedFunc,
	}
}

// InFlight returns the current number of active in-flight requests.
func (g *ConcurrencyGate) InFlight() int {
	g.mu.Lock()
	n := g.inFlight
	g.mu.Unlock()
	return n
}

// ShedCount returns the total number of requests shed due to capacity or queue timeout.
func (g *ConcurrencyGate) ShedCount() int64 {
	g.mu.Lock()
	n := g.shedCount
	g.mu.Unlock()
	return n
}
