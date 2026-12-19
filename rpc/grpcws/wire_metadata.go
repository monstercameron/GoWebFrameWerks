package grpcws

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Metadata stores case-normalized gRPC header and trailer key-value pairs.
type Metadata map[string][]string

// MD creates a normalized clone of m with lowercase ASCII keys.
func MD(m map[string][]string) Metadata {
	if len(m) == 0 {
		return nil
	}
	out := make(Metadata, len(m))
	for k, vals := range m {
		lk := toLowerASCII(k)
		if lk == "" {
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[lk] = append(out[lk], cp...)
	}
	return out
}

// Pairs constructs Metadata from alternating key/value string pairs.
// It panics with errcode.RPCBadRequest if len(kv) is odd.
func Pairs(kv ...string) Metadata {
	if len(kv)%2 != 0 {
		panic(errcode.New(errcode.RPCBadRequest, "grpcws: Pairs requires an even number of arguments", nil))
	}
	if len(kv) == 0 {
		return nil
	}
	out := make(Metadata, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		out.Append(kv[i], kv[i+1])
	}
	return out
}

// Get returns the slice of values associated with key k (case-insensitive).
func (md Metadata) Get(k string) []string {
	if len(md) == 0 {
		return nil
	}
	return md[toLowerASCII(k)]
}

// Append appends values to key k (normalized to lowercase ASCII).
func (md Metadata) Append(k string, vals ...string) {
	if md == nil || len(vals) == 0 {
		return
	}
	lk := toLowerASCII(k)
	if lk == "" {
		return
	}
	md[lk] = append(md[lk], vals...)
}

// Set replaces all values for key k (normalized to lowercase ASCII).
func (md Metadata) Set(k string, vals ...string) {
	if md == nil {
		return
	}
	lk := toLowerASCII(k)
	if lk == "" {
		return
	}
	cp := make([]string, len(vals))
	copy(cp, vals)
	md[lk] = cp
}

// Clone returns a deep copy of md.
func (md Metadata) Clone() Metadata {
	if len(md) == 0 {
		return nil
	}
	out := make(Metadata, len(md))
	for k, vals := range md {
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[k] = cp
	}
	return out
}

type outgoingMDKey struct{}
type incomingMDKey struct{}
type trailerHolderKey struct{}

// WithOutgoingMetadata returns a context carrying a merged copy of md for
// outbound client RPCs.
func WithOutgoingMetadata(ctx context.Context, md Metadata) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(md) == 0 {
		return ctx
	}
	existing, _ := OutgoingMetadata(ctx)
	merged := existing.Clone()
	if merged == nil {
		merged = make(Metadata, len(md))
	}
	for k, vals := range md {
		merged.Append(k, vals...)
	}
	return context.WithValue(ctx, outgoingMDKey{}, merged)
}

// OutgoingMetadata extracts outbound Metadata from ctx, if present.
func OutgoingMetadata(ctx context.Context) (Metadata, bool) {
	if ctx == nil {
		return nil, false
	}
	md, ok := ctx.Value(outgoingMDKey{}).(Metadata)
	if !ok || len(md) == 0 {
		return nil, false
	}
	return md, true
}

// WithIncomingMetadata returns a context carrying incoming Metadata for server handlers.
func WithIncomingMetadata(ctx context.Context, md Metadata) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(md) == 0 {
		return ctx
	}
	return context.WithValue(ctx, incomingMDKey{}, md.Clone())
}

// IncomingMetadata extracts incoming Metadata from ctx, if present.
func IncomingMetadata(ctx context.Context) (Metadata, bool) {
	if ctx == nil {
		return nil, false
	}
	md, ok := ctx.Value(incomingMDKey{}).(Metadata)
	if !ok || len(md) == 0 {
		return nil, false
	}
	return md, true
}

type trailerHolder struct {
	mu sync.Mutex
	md Metadata
}

func (h *trailerHolder) add(md Metadata) {
	if h == nil || len(md) == 0 {
		return
	}
	h.mu.Lock()
	if h.md == nil {
		h.md = make(Metadata, len(md))
	}
	for k, vals := range md {
		h.md.Append(k, vals...)
	}
	h.mu.Unlock()
}

func (h *trailerHolder) snapshot() Metadata {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	out := h.md.Clone()
	h.mu.Unlock()
	return out
}

func withTrailerHolder(ctx context.Context) (context.Context, *trailerHolder) {
	h := &trailerHolder{}
	return context.WithValue(ctx, trailerHolderKey{}, h), h
}

// SetTrailer attaches trailing Metadata to the active server RPC context.
func SetTrailer(ctx context.Context, md Metadata) {
	if ctx == nil || len(md) == 0 {
		return
	}
	if h, ok := ctx.Value(trailerHolderKey{}).(*trailerHolder); ok && h != nil {
		h.add(md)
	}
}
