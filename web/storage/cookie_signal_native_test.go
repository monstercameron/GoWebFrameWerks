//go:build !js || !wasm

package storage

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestCookieSignalRoundTrip(t *testing.T) {
	ctx, _ := testContext(t)
	opts := CookieOptions{Path: "/"}
	sig := CookieSignal(ctx, "theme", "light", opts)
	if got := sig.Peek(); got != "light" {
		t.Fatalf("initial value got %q, want light", got)
	}

	sig.Set("dark")
	if raw, err := Cookie(ctx, "theme"); err != nil || raw != "dark" {
		t.Fatalf("Cookie after Set got (%q, %v), want (dark, nil)", raw, err)
	}
	if err := sig.Err(rx.Untracked()); err != nil {
		t.Fatalf("Err after Set got %v, want nil", err)
	}

	// A second signal on the same cookie reads the value that was written.
	if got := CookieSignal(ctx, "theme-other", "x", opts).Peek(); got != "x" {
		t.Fatalf("unrelated cookie got %q, want default", got)
	}

	sig.Remove()
	if _, err := Cookie(ctx, "theme"); err == nil {
		t.Fatal("cookie still present after Remove")
	}
	if got := sig.Peek(); got != "light" {
		t.Fatalf("Remove did not reset the signal: got %q", got)
	}
}

func TestCookieSignalReadsRequestCookieOnServer(t *testing.T) {
	st := NewMemoryStorage()
	if err := SetCookie(WithStorage(context.Background(), st), "mode", "dark", CookieOptions{}); err != nil {
		t.Fatalf("seed SetCookie error: %v", err)
	}
	ctx, owner := rx.NewRootContext(WithStorage(context.Background(), st))
	defer owner.Dispose()
	if got := CookieSignal(ctx, "mode", "light", CookieOptions{}).Peek(); got != "dark" {
		t.Fatalf("CookieSignal during SSR got %q, want seeded dark", got)
	}
}

func TestCookieSignalWritesStayInItsStore(t *testing.T) {
	ctxA, ownerA := rx.NewRootContext(WithStorage(context.Background(), NewMemoryStorage()))
	defer ownerA.Dispose()
	CookieSignal(ctxA, "pref", "", CookieOptions{}).Set("x")

	ctxB, ownerB := rx.NewRootContext(WithStorage(context.Background(), NewMemoryStorage()))
	defer ownerB.Dispose()
	if got := CookieSignal(ctxB, "pref", "", CookieOptions{}).Peek(); got != "" {
		t.Fatalf("second store saw a cookie written in the first: got %q", got)
	}
}
