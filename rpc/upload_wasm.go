//go:build js && wasm

package rpc

import "context"

func attachUploadHandler[Out any](_ *procMeta, _ func(ctx context.Context, file UploadedFile) (Out, error)) {
}
