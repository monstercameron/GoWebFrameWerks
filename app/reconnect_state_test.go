//go:build !js || !wasm

package app

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestReconnectEnvelopeCodecRoundTripAndValidation(t *testing.T) {
	env := ReconnectEnvelope{
		Version:     ReconnectStateVersion,
		SavedAtUnix: 1734567890,
		TTLSec:      300,
		Entries: map[string]string{
			"plain":     "hello",
			"empty":     "",
			"":          "empty-key-val",
			"special":   "line1\nline2\r\nlen:99\x00utf8-日本語",
			"key:with:": "val\nwith\nnewlines",
		},
	}

	enc1 := encodeReconnectEnvelope(env)
	enc2 := encodeReconnectEnvelope(env)
	if enc1 != enc2 {
		t.Fatal("encodeReconnectEnvelope is not deterministic")
	}

	dec, ok := decodeReconnectEnvelope(enc1)
	if !ok {
		t.Fatal("decodeReconnectEnvelope failed on valid envelope")
	}
	if dec.Version != env.Version || dec.SavedAtUnix != env.SavedAtUnix || dec.TTLSec != env.TTLSec {
		t.Fatalf("header mismatch: got %+v, want %+v", dec, env)
	}
	if !maps.Equal(dec.Entries, env.Entries) {
		t.Fatalf("entries mismatch: got %+v, want %+v", dec.Entries, env.Entries)
	}

	invalid := []string{
		"",
		"not-framed",
		"-1:a\n",
		"1:1\n1:2\n1:3\n3:key\n", // dangling key with no value
		"1:1\n1:x\n1:3\n",        // non-numeric savedAt
		"1:1\n1:2\n2:-5\n",       // negative TTL
		"999999:abc\n",           // truncated payload
		"1:1\t1:2\n1:3\n",        // wrong delimiter
		"+1:1\n1:2\n1:3\n",       // non-canonical sign
	}
	for _, raw := range invalid {
		if _, ok := decodeReconnectEnvelope(raw); ok {
			t.Errorf("decodeReconnectEnvelope accepted invalid payload %q", raw)
		}
	}
}

func TestReconnectStoreSaveRestoreBatchAndCleanup(t *testing.T) {
	ns := "test-batch-" + t.Name()
	now := time.Unix(1700000000, 0)

	store1 := NewReconnectStore(ns, 30*time.Second)
	store1.now = func() time.Time { return now }
	defer store1.Clear()

	ctx1, owner1 := rx.NewRootContext(context.Background())

	draft := rx.New("hello world")
	tab := rx.New("settings")

	store1.Register(ctx1, "draft", draft.Peek, func(v string) { draft.Set(v) })
	store1.Register(ctx1, "tab", tab.Peek, func(v string) { tab.Set(v) })

	if err := store1.Save(); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// Simulate reconnect / reload with a fresh store & owner.
	owner1.Dispose()
	store2 := NewReconnectStore(ns, 30*time.Second)
	store2.now = func() time.Time { return now.Add(10 * time.Second) }

	ctx2, owner2 := rx.NewRootContext(context.Background())
	defer owner2.Dispose()

	restoredDraft := rx.New("")
	restoredTab := rx.New("")
	effectRuns := 0
	rx.WatchSync(ctx2, func(tr *rx.Track) {
		_ = restoredDraft.Get(tr)
		_ = restoredTab.Get(tr)
		effectRuns++
	})
	if effectRuns != 1 {
		t.Fatalf("initial WatchSync runs = %d, want 1", effectRuns)
	}

	store2.Register(ctx2, "draft", restoredDraft.Peek, func(v string) { restoredDraft.Set(v) })
	store2.Register(ctx2, "tab", restoredTab.Peek, func(v string) { restoredTab.Set(v) })

	n, ok := store2.Restore()
	if !ok || n != 2 {
		t.Fatalf("Restore() = (%d, %v), want (2, true)", n, ok)
	}
	if restoredDraft.Peek() != "hello world" || restoredTab.Peek() != "settings" {
		t.Fatalf("restored values mismatch: draft=%q tab=%q", restoredDraft.Peek(), restoredTab.Peek())
	}
	// Because Restore runs callbacks inside rt.Batch, WatchSync re-runs once instead of twice.
	if effectRuns != 2 {
		t.Fatalf("WatchSync runs after batched Restore = %d, want 2", effectRuns)
	}

	// Re-registering the same key must survive the old owner's cleanup.
	ctxOld, ownerOld := rx.NewRootContext(context.Background())
	ctxNew, ownerNew := rx.NewRootContext(context.Background())
	defer ownerNew.Dispose()

	store2.Register(ctxOld, "shared", func() string { return "old" }, nil)
	store2.Register(ctxNew, "shared", func() string { return "new" }, nil)
	ownerOld.Dispose()
	if err := store2.Save(); err != nil {
		t.Fatalf("Save after re-register failed: %v", err)
	}
	raw, found := readReconnectRaw(store2.storageKey)
	if !found {
		t.Fatal("expected stored snapshot")
	}
	env, valid := decodeReconnectEnvelope(raw)
	if !valid || env.Entries["shared"] != "new" {
		t.Fatalf("expected newer registration to survive old cleanup, got valid=%v entries=%+v", valid, env.Entries)
	}
}

func TestReconnectStoreExpirationVersionMismatchCorruptAndSizeCap(t *testing.T) {
	ns := "test-lifecycle-" + t.Name()
	now := time.Unix(1700001000, 0)

	store := NewReconnectStore(ns, 10*time.Second)
	store.now = func() time.Time { return now }
	defer store.Clear()

	var gotVal string
	store.Register(context.Background(), "k", func() string { return "v1" }, func(v string) { gotVal = v })

	if err := store.Save(); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	// Expired snapshot fails Restore and is removed from storage.
	store.now = func() time.Time { return now.Add(10 * time.Second) }
	if n, ok := store.Restore(); ok || n != 0 {
		t.Fatalf("expired Restore() = (%d, %v), want (0, false)", n, ok)
	}
	if _, found := readReconnectRaw(store.storageKey); found {
		t.Fatal("expected expired snapshot to be removed")
	}

	// Wrong schema version fails Restore and is removed.
	badVer := encodeReconnectEnvelope(ReconnectEnvelope{
		Version:     "999",
		SavedAtUnix: now.Unix(),
		TTLSec:      60,
		Entries:     map[string]string{"k": "old"},
	})
	_ = writeReconnectRaw(store.storageKey, badVer)
	store.now = func() time.Time { return now }
	if n, ok := store.Restore(); ok || n != 0 {
		t.Fatalf("wrong-version Restore() = (%d, %v), want (0, false)", n, ok)
	}
	if _, found := readReconnectRaw(store.storageKey); found {
		t.Fatal("expected wrong-version snapshot to be removed")
	}

	// Corrupt snapshot fails Restore and is removed.
	_ = writeReconnectRaw(store.storageKey, "corrupt-bytes")
	if n, ok := store.Restore(); ok || n != 0 {
		t.Fatalf("corrupt Restore() = (%d, %v), want (0, false)", n, ok)
	}
	if _, found := readReconnectRaw(store.storageKey); found {
		t.Fatal("expected corrupt snapshot to be removed")
	}

	// Size cap rejects payloads > 256 KiB without clobbering a prior valid snapshot.
	if err := store.Save(); err != nil {
		t.Fatalf("initial Save failed: %v", err)
	}
	big := strings.Repeat("x", MaxReconnectStateBytes+1)
	store.Register(context.Background(), "huge", func() string { return big }, nil)
	if err := store.Save(); !errors.Is(err, ErrReconnectStateTooLarge) {
		t.Fatalf("oversized Save err = %v, want ErrReconnectStateTooLarge", err)
	}
	// Prior valid snapshot must still be intact.
	if n, ok := store.Restore(); !ok || n != 1 || gotVal != "v1" {
		t.Fatalf("prior valid snapshot damaged: n=%d ok=%v gotVal=%q", n, ok, gotVal)
	}

	// Nil receiver safety.
	var nilStore *ReconnectStore
	nilStore.Register(context.Background(), "x", func() string { return "" }, nil)
	if err := nilStore.Save(); err != nil {
		t.Errorf("nil Save err = %v", err)
	}
	if n, ok := nilStore.Restore(); ok || n != 0 {
		t.Errorf("nil Restore = (%d, %v)", n, ok)
	}
	nilStore.Clear()
}
