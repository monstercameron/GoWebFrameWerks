//go:build !js || !wasm

package locks

import "context"

func supportedPlatform() bool {
	return false
}

func requestPlatform(ctx context.Context, name string, opts Options, fn func(context.Context) error) error {
	mgr := managerFromContext(ctx)
	if mgr == nil {
		mgr = defaultManager
	}
	return mgr.Request(ctx, name, opts, fn)
}

func queryPlatform(ctx context.Context) (Snapshot, error) {
	mgr := managerFromContext(ctx)
	if mgr == nil {
		mgr = defaultManager
	}
	return mgr.Query(ctx)
}
