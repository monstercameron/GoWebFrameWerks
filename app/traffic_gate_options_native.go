//go:build !js || !wasm

package app

import "net/http"

// GateOption configures a ConcurrencyGate built by NewConcurrencyGateWith. The
// options are functions rather than ConcurrencyGateConfig fields, because a
// struct that holds a func or an interface is not comparable, and a field added
// to the config would break existing comparisons.
type GateOption func(*ConcurrencyGate)

// GateExempt makes requests that fn accepts bypass the gate. An exempt request
// takes no execution slot, never queues and is never shed, so health probes and
// /_fw/ assets stay reachable under load. fn runs before the gate, with no gate
// lock held. A nil fn is ignored.
func GateExempt(fn func(*http.Request) bool) GateOption {
	return func(g *ConcurrencyGate) {
		if fn != nil {
			g.exempt = fn
		}
	}
}

// GateOnShed serves the response for a rejected request in place of the default
// plain-text 503. Retry-After and Cache-Control: no-store are set first, and h
// may replace them. h runs with no gate lock or slot held. A nil h is ignored.
func GateOnShed(h http.Handler) GateOption {
	return func(g *ConcurrencyGate) {
		if h != nil {
			g.onShed = h
		}
	}
}

// GateOnShedFunc calls fn once for each rejected request, before the response is
// written, for logging or metrics. fn runs with no gate lock or slot held. A nil
// fn is ignored.
func GateOnShedFunc(fn func(*http.Request)) GateOption {
	return func(g *ConcurrencyGate) {
		if fn != nil {
			g.onShedFunc = fn
		}
	}
}

// NewConcurrencyGateWith creates a ConcurrencyGate from cfg, as NewConcurrencyGate
// does, and then applies opts in order.
func NewConcurrencyGateWith(cfg ConcurrencyGateConfig, opts ...GateOption) *ConcurrencyGate {
	g := NewConcurrencyGate(cfg)
	for _, opt := range opts {
		if opt != nil {
			opt(g)
		}
	}
	return g
}
