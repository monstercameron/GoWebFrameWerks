//go:build !js || !wasm

package vitals

import "context"

func observePlatform(ctx context.Context, onReport func(Metric)) func() {
	r, ok := reporterFromContext(ctx)
	if !ok {
		return bindCleanup(ctx, nil)
	}
	unsub := r.subscribe(onReport)
	return bindCleanup(ctx, unsub)
}
