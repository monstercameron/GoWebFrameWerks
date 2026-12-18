//go:build !js || !wasm

package media

import (
	"context"
	"sync"
)

type providerCtxKey struct{}

var (
	defaultProviderMu sync.RWMutex
	defaultProv       Provider
)

// WithProvider attaches p to ctx so media calls in native builds delegate to p.
// Passing a nil ctx starts from context.Background().
func WithProvider(ctx context.Context, p Provider) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, providerCtxKey{}, p)
}

// SetProvider installs a package-level default Provider for native builds
// (including functions that do not take a context such as IsTypeSupported and
// SetPlaybackState) and returns a restore function that reverts to the previous
// provider.
func SetProvider(p Provider) (restore func()) {
	defaultProviderMu.Lock()
	prev := defaultProv
	defaultProv = p
	defaultProviderMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			defaultProviderMu.Lock()
			defaultProv = prev
			defaultProviderMu.Unlock()
		})
	}
}

func defaultProvider() Provider {
	defaultProviderMu.RLock()
	p := defaultProv
	defaultProviderMu.RUnlock()
	return p
}

func resolveProvider(ctx context.Context) Provider {
	if ctx != nil {
		if p, ok := ctx.Value(providerCtxKey{}).(Provider); ok && p != nil {
			return p
		}
	}
	return defaultProvider()
}

// JSStream returns the underlying browser js.Value MediaStream on js/wasm, or
// (nil, false) on native targets.
func (s *MediaStream) JSStream() (any, bool) {
	return nil, false
}

func getUserMediaPlatform(_ context.Context, _ MediaConstraints) (StreamBackend, error) {
	return nil, ErrUnavailable
}

func newRecorderPlatform(_ context.Context, _ *MediaStream, _ RecorderOptions, _ RecorderCallbacks) (RecorderBackend, error) {
	return nil, ErrUnavailable
}

func isTypeSupportedPlatform(_ string) bool {
	return false
}

func setMediaSessionPlatform(_ context.Context, _ MediaMetadata, _ MediaSessionHandlers) (clear func()) {
	return func() {}
}

func setPlaybackStatePlatform(_ MediaPlaybackState) {}
