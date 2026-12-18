//go:build !js || !wasm

package h

import "github.com/monstercameron/GoWebFrameWerks/internal/view"

func platformDocumentDelegator() view.DocumentDelegator {
	return nil
}
