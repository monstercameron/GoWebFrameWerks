//go:build js && wasm

package h

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
)

func platformDocumentDelegator() view.DocumentDelegator {
	return wasmel.DocumentDelegator()
}
