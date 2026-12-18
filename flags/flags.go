// Package flags provides context-scoped feature flag evaluation, static
// providers, and deterministic FNV-1a rollout bucketing.
package flags

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var providerKey = rx.NewContextKey[Provider]("flags.provider")

// Provider evaluates feature flags and variants for a request or app context.
type Provider interface {
	Enabled(ctx context.Context, flag string) bool
	Variant(ctx context.Context, flag string) string
	Snapshot(ctx context.Context) map[string]bool
}

// StaticProvider is an immutable in-memory Provider backed by static maps.
type StaticProvider struct {
	bools    map[string]bool
	variants map[string]string
}

// NewStatic constructs a StaticProvider from copies of bools and variants.
func NewStatic(bools map[string]bool, variants map[string]string) *StaticProvider {
	bCopy := make(map[string]bool, len(bools))
	for k, v := range bools {
		bCopy[k] = v
	}
	vCopy := make(map[string]string, len(variants))
	for k, v := range variants {
		vCopy[k] = v
	}
	return &StaticProvider{
		bools:    bCopy,
		variants: vCopy,
	}
}

// Enabled reports whether flag is enabled.
func (s *StaticProvider) Enabled(_ context.Context, flag string) bool {
	if s == nil {
		return false
	}
	return s.bools[flag]
}

// Variant returns the configured variant string for flag, or "".
func (s *StaticProvider) Variant(_ context.Context, flag string) string {
	if s == nil {
		return ""
	}
	return s.variants[flag]
}

// Snapshot returns a detached copy of all boolean flag states.
func (s *StaticProvider) Snapshot(_ context.Context) map[string]bool {
	if s == nil || len(s.bools) == 0 {
		return nil
	}
	out := make(map[string]bool, len(s.bools))
	for k, v := range s.bools {
		out[k] = v
	}
	return out
}

// WithProvider binds p to ctx.
func WithProvider(ctx context.Context, p Provider) context.Context {
	return rx.Provide(ctx, providerKey, p)
}

// Enabled evaluates flag using the Provider bound to ctx, returning false if none.
func Enabled(ctx context.Context, flag string) bool {
	if p, ok := rx.Use(ctx, providerKey); ok && p != nil {
		return p.Enabled(ctx, flag)
	}
	return false
}

// Variant evaluates flag's variant using the Provider bound to ctx, returning "" if none.
func Variant(ctx context.Context, flag string) string {
	if p, ok := rx.Use(ctx, providerKey); ok && p != nil {
		return p.Variant(ctx, flag)
	}
	return ""
}

// Snapshot returns the flag snapshot from the Provider bound to ctx, or nil if none.
func Snapshot(ctx context.Context) map[string]bool {
	if p, ok := rx.Use(ctx, providerKey); ok && p != nil {
		return p.Snapshot(ctx)
	}
	return nil
}

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

// DeterministicBucket hashes (userID, flag) with 64-bit FNV-1a and returns a
// deterministic bucket in [0, 99] for percentage rollouts.
func DeterministicBucket(userID, flag string) uint32 {
	h := fnvOffset64
	for i := 0; i < len(userID); i++ {
		h ^= uint64(userID[i])
		h *= fnvPrime64
	}
	// Separator byte prevents ("ab","c") from colliding with ("a","bc").
	h ^= 0
	h *= fnvPrime64
	for i := 0; i < len(flag); i++ {
		h ^= uint64(flag[i])
		h *= fnvPrime64
	}
	return uint32(h % 100)
}
