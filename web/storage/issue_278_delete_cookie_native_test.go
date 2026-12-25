//go:build !js || !wasm

package storage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/storage"
)

func TestIssue278DeleteCookieWithOptionsNative(t *testing.T) {
	ctx := context.Background()
	if err := storage.SetCookie(ctx, "pref", "dark", storage.CookieOptions{Path: "/app", Secure: true, SameSite: storage.SameSiteLax}); err != nil {
		t.Fatalf("SetCookie: %v", err)
	}
	if err := storage.DeleteCookieWithOptions(ctx, "pref", storage.CookieOptions{Path: "/app", Secure: true, SameSite: storage.SameSiteLax}); err != nil {
		t.Fatalf("DeleteCookieWithOptions: %v", err)
	}
	if _, err := storage.Cookie(ctx, "pref"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Cookie after delete: got err=%v, want ErrNotFound", err)
	}
}
