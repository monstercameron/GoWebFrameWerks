// Package peerctx carries the request endpoint resolved by app.ResolvePeer to
// packages that must not import app (rpc, rpc/grpcws).
//
// A value is stored only by app.ResolvePeer after it validated the forwarding
// headers against its trusted proxy list. Consumers must treat its absence as
// "use the socket peer, Host and TLS state of the request".
package peerctx

import (
	"context"
	"net/netip"
)

// Peer is the validated external endpoint of a request.
type Peer struct {
	// Host is the lowercase external host[:port].
	Host string
	// Scheme is "http" or "https".
	Scheme string
	// Client is the canonical client address; the zero Addr when unknown.
	Client netip.Addr
}

type key struct{}

// With returns ctx carrying p.
func With(ctx context.Context, p Peer) context.Context {
	return context.WithValue(ctx, key{}, p)
}

// From returns the Peer stored by With. The second result is false when none
// was stored or its Host is empty.
func From(ctx context.Context) (Peer, bool) {
	p, ok := ctx.Value(key{}).(Peer)
	return p, ok && p.Host != ""
}

type ssrKey struct{}

// WithSSRLookup marks ctx so that in-process SSR RPC dispatch fills
// Call.ClientAddr from the Peer. app sets it for app.WithResolvedPeer. It only
// enables the lookup; the address still comes solely from a validated Peer.
func WithSSRLookup(ctx context.Context) context.Context {
	return context.WithValue(ctx, ssrKey{}, true)
}

// SSRLookup reports whether WithSSRLookup marked ctx.
func SSRLookup(ctx context.Context) bool {
	on, _ := ctx.Value(ssrKey{}).(bool)
	return on
}
