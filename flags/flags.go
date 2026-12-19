// Package flags provides context-scoped feature flag evaluation, static and
// live reactive remote providers, exposure event hooks, and deterministic
// FNV-1a rollout bucketing.
package flags

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type (
	providerContextKey struct{}
	exposureContextKey struct{}
)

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
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, providerContextKey{}, p)
}

// WithExposureHook binds an exposure callback to ctx so context-scoped
// evaluations (Enabled, Variant, BindEnabled, BindVariant) emit ExposureEvents.
func WithExposureHook(ctx context.Context, fn func(ExposureEvent)) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, exposureContextKey{}, fn)
}

func contextProvider(ctx context.Context) Provider {
	if ctx == nil {
		return nil
	}
	p, _ := ctx.Value(providerContextKey{}).(Provider)
	return p
}

func contextExposureHook(ctx context.Context) func(ExposureEvent) {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(exposureContextKey{}).(func(ExposureEvent))
	return fn
}

// Enabled evaluates flag using the Provider bound to ctx, returning false if none.
func Enabled(ctx context.Context, flag string) bool {
	hook := contextExposureHook(ctx)
	if p := contextProvider(ctx); p != nil {
		val := p.Enabled(ctx, flag)
		if hook != nil {
			defaulted := false
			if sp, isStatic := p.(*StaticProvider); isStatic {
				if sp == nil {
					defaulted = true
				} else {
					_, exists := sp.bools[flag]
					defaulted = !exists
				}
			} else if rf, isRemote := p.(*RemoteFlags); isRemote {
				v, exists, _ := rf.readSource(flag)
				_, isBool := v.(bool)
				defaulted = !exists || !isBool
			}
			emitExposure(hook, flag, val, defaulted)
		}
		return val
	}
	emitExposure(hook, flag, false, true)
	return false
}

// Variant evaluates flag's variant using the Provider bound to ctx, returning "" if none.
func Variant(ctx context.Context, flag string) string {
	hook := contextExposureHook(ctx)
	if p := contextProvider(ctx); p != nil {
		val := p.Variant(ctx, flag)
		if hook != nil {
			defaulted := false
			if sp, isStatic := p.(*StaticProvider); isStatic {
				if sp == nil {
					defaulted = true
				} else {
					_, exists := sp.variants[flag]
					defaulted = !exists
				}
			} else if rf, isRemote := p.(*RemoteFlags); isRemote {
				v, exists, _ := rf.readSource(flag)
				_, isStr := v.(string)
				defaulted = !exists || !isStr
			}
			emitExposure(hook, flag, val, defaulted)
		}
		return val
	}
	emitExposure(hook, flag, "", true)
	return ""
}

// BindEnabled returns a reactive Getter[bool] for flag using the Provider bound
// to ctx. If the Provider is reactive (such as *RemoteFlags), the getter
// automatically re-evaluates when live flag updates arrive.
func BindEnabled(ctx context.Context, flag string) rx.Getter[bool] {
	if ctx != nil {
		if p := contextProvider(ctx); p != nil {
			if rp, isReactive := p.(reactiveProvider); isReactive {
				inner := rp.bindEnabled(ctx, flag)
				hook := contextExposureHook(ctx)
				if hook == nil {
					return inner
				}
				return func(t *rx.Track) bool {
					val := inner(t)
					defaulted := false
					if rf, isRemote := p.(*RemoteFlags); isRemote {
						v, exists, _ := rf.readSource(flag)
						_, isBool := v.(bool)
						defaulted = !exists || !isBool
					}
					emitExposure(hook, flag, val, defaulted)
					return val
				}
			}
		}
	}
	return func(*rx.Track) bool {
		return Enabled(ctx, flag)
	}
}

// BindVariant returns a reactive Getter[string] for flag's variant using the
// Provider bound to ctx. If the Provider is reactive (such as *RemoteFlags),
// the getter automatically re-evaluates when live flag updates arrive.
func BindVariant(ctx context.Context, flag string) rx.Getter[string] {
	if ctx != nil {
		if p := contextProvider(ctx); p != nil {
			if rp, isReactive := p.(reactiveProvider); isReactive {
				inner := rp.bindVariant(ctx, flag)
				hook := contextExposureHook(ctx)
				if hook == nil {
					return inner
				}
				return func(t *rx.Track) string {
					val := inner(t)
					defaulted := false
					if rf, isRemote := p.(*RemoteFlags); isRemote {
						v, exists, _ := rf.readSource(flag)
						_, isStr := v.(string)
						defaulted = !exists || !isStr
					}
					emitExposure(hook, flag, val, defaulted)
					return val
				}
			}
		}
	}
	return func(*rx.Track) string {
		return Variant(ctx, flag)
	}
}

// Snapshot returns the flag snapshot from the Provider bound to ctx, or nil if none.
func Snapshot(ctx context.Context) map[string]bool {
	if p := contextProvider(ctx); p != nil {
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
