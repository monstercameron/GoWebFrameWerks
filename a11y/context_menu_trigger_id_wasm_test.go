//go:build js && wasm

package a11y_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
)

func TestContextMenuTriggerIDOptionWasm(t *testing.T) {
	const want = "app-context-trigger"
	cm := a11y.NewContextMenu(context.Background(), a11y.ContextMenuOptions{TriggerID: want})
	if got := cm.TriggerID(); got != want {
		t.Fatalf("TriggerID() = %q, want %q", got, want)
	}
}
