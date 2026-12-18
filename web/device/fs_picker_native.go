//go:build !js || !wasm

package device

import "context"

func supportsFileSystemAccessPlatform() bool {
	return false
}

func openFilePlatform(_ context.Context, _ OpenFileOptions) ([]PickedFile, error) {
	return nil, ErrUnavailable
}

func saveFilePlatform(_ context.Context, _ []byte, _ SaveFileOptions) error {
	return ErrUnavailable
}
