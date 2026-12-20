//go:build js && wasm && fwdev

package app

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/devtools"
)

// installDevtools installs the dev console for the lifetime of ctx. It is linked only in
// fwdev builds so that production Wasm binaries carry no devtools code.
func installDevtools(ctx context.Context) {
	devtools.Install(ctx)
}
