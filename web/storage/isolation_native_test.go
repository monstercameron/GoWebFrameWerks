//go:build !js || !wasm

package storage

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Writes made through a context without a Storage must not be visible to any
// other caller. Server code has no process-wide store to share.
func TestStoredSignalWithoutStoreIsNotShared(t *testing.T) {
	writer := LocalSignal(context.Background(), "mode", "")
	writer.Set("dark")
	if got := writer.Peek(); got != "dark" {
		t.Fatalf("writer Peek got %q, want dark", got)
	}

	reader := LocalSignal(context.Background(), "mode", "")
	if got := reader.Peek(); got != "" {
		t.Fatalf("second signal saw another caller's write: got %q, want empty", got)
	}
	session := SessionSignal(context.Background(), "mode", "")
	if got := session.Peek(); got != "" {
		t.Fatalf("session signal saw a local write: got %q", got)
	}
}

func TestSessionAndLocalWithStoreDoNotShareAcrossStores(t *testing.T) {
	ctxA, ownerA := rx.NewRootContext(WithStorage(context.Background(), NewMemoryStorage()))
	defer ownerA.Dispose()
	ctxB, ownerB := rx.NewRootContext(WithStorage(context.Background(), NewMemoryStorage()))
	defer ownerB.Dispose()

	SessionSignal(ctxA, "draft", "").Set("a-draft")
	if got := SessionSignal(ctxB, "draft", "").Peek(); got != "" {
		t.Fatalf("store B saw store A's session value: got %q", got)
	}
}
