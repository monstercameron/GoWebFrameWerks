//go:build !js || !wasm

package storage

import "context"

func estimatePlatform(_ context.Context) (StorageEstimate, error) {
	return StorageEstimate{Supported: false}, nil
}

func persistPlatform(_ context.Context) (bool, error) {
	return false, nil
}

func persistedPlatform(_ context.Context) (bool, error) {
	return false, nil
}
