// Package buildskew provides a zero-dependency shared event type and
// observer hub for client/server build version mismatch detection across
// package rpc and package app without pulling encoding/json or reflect into
// app's js/wasm build.
package buildskew

import (
	"context"
	"sync"
)

// Info describes a detected client/server build version mismatch reported
// from RPC response headers (X-FW-Build, X-FW-Reload-Max) or HTTP 426.
type Info struct {
	ClientBuild      string
	ServerBuild      string
	ReloadMaxSeconds int
	Required         bool
	StatusCode       int
}

type subscriber struct {
	id uint64
	fn func(Info)
}

// Hub fans out build update notifications to registered observers.
// All methods are safe for concurrent use, and observers may safely subscribe
// or unsubscribe from inside a notification callback.
type Hub struct {
	mu     sync.RWMutex
	nextID uint64
	subs   []subscriber
}

type hubKey struct{}

var defaultHub = &Hub{}

// NewHub constructs an isolated build skew observer hub.
func NewHub() *Hub {
	return &Hub{}
}

// WithHub attaches hub to ctx so observers and RPC calls share an isolated
// notification scope.
func WithHub(ctx context.Context, hub *Hub) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, hubKey{}, hub)
}

// HubFromContext returns the Hub attached to ctx, or the package default hub.
func HubFromContext(ctx context.Context) *Hub {
	if ctx != nil {
		if h, ok := ctx.Value(hubKey{}).(*Hub); ok && h != nil {
			return h
		}
	}
	return defaultHub
}

// Subscribe registers fn on h and returns an idempotent unsubscribe function.
func (h *Hub) Subscribe(fn func(Info)) func() {
	if h == nil || fn == nil {
		return func() {}
	}
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	h.subs = append(h.subs, subscriber{id: id, fn: fn})
	h.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			for i, s := range h.subs {
				if s.id == id {
					copy(h.subs[i:], h.subs[i+1:])
					h.subs[len(h.subs)-1] = subscriber{}
					h.subs = h.subs[:len(h.subs)-1]
					return
				}
			}
		})
	}
}

// Notify delivers info to all currently subscribed observers outside the lock.
func (h *Hub) Notify(info Info) {
	if h == nil {
		return
	}
	h.mu.RLock()
	if len(h.subs) == 0 {
		h.mu.RUnlock()
		return
	}
	snap := make([]func(Info), len(h.subs))
	for i, s := range h.subs {
		snap[i] = s.fn
	}
	h.mu.RUnlock()

	for _, fn := range snap {
		fn(info)
	}
}
