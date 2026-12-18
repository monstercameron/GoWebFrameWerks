//go:build js && wasm && production

package app

import (
	"syscall/js"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func installHotSwap(_ *wasmRuntime, _ *rx.Owner, _ js.Value) {}

func restoreHotSwapSignals(_ *wasmRuntime) {}
