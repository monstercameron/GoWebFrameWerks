//go:build js && wasm

package main

import (
	"context"

	enterprisegrid "github.com/monstercameron/GoWebFrameWerks/examples/09-enterprise-1k-grid"
)

func main() {
	_ = enterprisegrid.NewApp().MountContext(context.Background(), "#app")
}
