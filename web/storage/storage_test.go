//go:build !js || !wasm

package storage

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func testContext(t *testing.T) (context.Context, *Storage) {
	t.Helper()
	st := NewMemoryStorage()
	ctx, owner := rx.NewRootContext(WithStorage(context.Background(), st))
	t.Cleanup(owner.Dispose)
	return ctx, st
}

func TestBuiltInCodecs(t *testing.T) {
	t.Run("StringCodec", func(t *testing.T) {
		enc, err := StringCodec.Encode("hello")
		if err != nil {
			t.Fatalf("Encode error: %v", err)
		}
		dec, err := StringCodec.Decode(enc)
		if err != nil || dec != "hello" {
			t.Fatalf("got (%q, %v), want (%q, nil)", dec, err, "hello")
		}
	})

	t.Run("IntCodec", func(t *testing.T) {
		enc, err := IntCodec.Encode(42)
		if err != nil || enc != "42" {
			t.Fatalf("got (%q, %v), want (%q, nil)", enc, err, "42")
		}
		dec, err := IntCodec.Decode("42")
		if err != nil || dec != 42 {
			t.Fatalf("got (%d, %v), want (42, nil)", dec, err)
		}
		if _, err := IntCodec.Decode("bad"); err == nil {
			t.Fatal("expected error for invalid int")
		}
	})

	t.Run("BoolCodec", func(t *testing.T) {
		enc, err := BoolCodec.Encode(true)
		if err != nil || enc != "true" {
			t.Fatalf("got (%q, %v), want (%q, nil)", enc, err, "true")
		}
		dec, err := BoolCodec.Decode("true")
		if err != nil || !dec {
			t.Fatalf("got (%v, %v), want (true, nil)", dec, err)
		}
		if _, err := BoolCodec.Decode("nope"); err == nil {
			t.Fatal("expected error for invalid bool")
		}
	})

	t.Run("Float64Codec", func(t *testing.T) {
		enc, err := Float64Codec.Encode(3.14)
		if err != nil {
			t.Fatalf("Encode error: %v", err)
		}
		dec, err := Float64Codec.Decode(enc)
		if err != nil || dec != 3.14 {
			t.Fatalf("got (%v, %v), want (3.14, nil)", dec, err)
		}
		if _, err := Float64Codec.Decode("NaN_invalid"); err == nil {
			t.Fatal("expected error for invalid float64")
		}
	})
}

func TestLocalAndSessionSignals(t *testing.T) {
	ctx, st := testContext(t)

	theme := LocalSignal(ctx, "theme", "light")
	if got := theme.Peek(); got != "light" {
		t.Fatalf("got %q, want %q", got, "light")
	}
	if err := theme.Err(rx.Untracked()); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}

	theme.Set("dark")
	if got := theme.Peek(); got != "dark" {
		t.Fatalf("got %q, want %q", got, "dark")
	}
	if raw, ok := st.RawGet(AreaLocal, "theme"); !ok || raw != "dark" {
		t.Fatalf("RawGet got (%q, %v), want (%q, true)", raw, ok, "dark")
	}

	// Same runtime + key shares the exact same StoredSignal instance.
	theme2 := LocalSignal(ctx, "theme", "light")
	if theme2 != theme {
		t.Fatal("expected shared StoredSignal for same runtime and key")
	}

	// Different runtime with same Storage reads persisted value.
	ctx2, owner2 := rx.NewRootContext(WithStorage(context.Background(), st))
	defer owner2.Dispose()
	theme3 := LocalSignal(ctx2, "theme", "light")
	if theme3 == theme {
		t.Fatal("expected distinct StoredSignal for distinct runtime")
	}
	if got := theme3.Peek(); got != "dark" {
		t.Fatalf("got %q, want %q", got, "dark")
	}

	// SessionSignal uses AreaSession independently of AreaLocal.
	count := SessionSignal(ctx, "count", 1)
	count.Update(func(v int) int { return v + 4 })
	if got := count.Peek(); got != 5 {
		t.Fatalf("got %d, want 5", got)
	}
	if raw, ok := st.RawGet(AreaSession, "count"); !ok || raw != "5" {
		t.Fatalf("session RawGet got (%q, %v), want (%q, true)", raw, ok, "5")
	}
	if _, ok := st.RawGet(AreaLocal, "count"); ok {
		t.Fatal("session key leaked into local storage")
	}

	// Remove resets to default and deletes key.
	count.Remove()
	if got := count.Peek(); got != 1 {
		t.Fatalf("got %d after Remove, want 1", got)
	}
	if _, ok := st.RawGet(AreaSession, "count"); ok {
		t.Fatal("expected session key to be deleted after Remove")
	}
}

type customPair struct {
	A int
	B string
}

type customPairCodec struct{}

func (customPairCodec) Encode(v customPair) (string, error) {
	return strconv.Itoa(v.A) + "|" + v.B, nil
}

func (customPairCodec) Decode(raw string) (customPair, error) {
	idx := strings.IndexByte(raw, '|')
	if idx < 0 {
		return customPair{}, errors.New("invalid pair")
	}
	a, err := strconv.Atoi(raw[:idx])
	if err != nil {
		return customPair{}, err
	}
	return customPair{A: a, B: raw[idx+1:]}, nil
}

func TestCustomCodecAndVersioning(t *testing.T) {
	ctx, st := testContext(t)

	// Missing codec for custom struct reports ErrNoCodec.
	noCodec := LocalSignal(ctx, "bad_struct", customPair{A: 1, B: "x"})
	if !errors.Is(noCodec.Err(rx.Untracked()), ErrNoCodec) {
		t.Fatalf("got err %v, want ErrNoCodec", noCodec.Err(rx.Untracked()))
	}

	// Seed unversioned (v0) data, then open with v2 migration.
	st.RawSet(AreaLocal, "pair", "7")
	sig := LocalSignal(ctx, "pair", customPair{},
		WithCodec[customPair](customPairCodec{}),
		WithVersion[customPair](2, func(oldVer int, raw string) (customPair, error) {
			if oldVer == 0 {
				n, err := strconv.Atoi(raw)
				if err != nil {
					return customPair{}, err
				}
				return customPair{A: n, B: "migrated"}, nil
			}
			return customPair{}, errors.New("unexpected version")
		}),
	)
	if err := sig.Err(rx.Untracked()); err != nil {
		t.Fatalf("unexpected migration err: %v", err)
	}
	if got := sig.Peek(); got.A != 7 || got.B != "migrated" {
		t.Fatalf("got %+v, want {7 migrated}", got)
	}
	raw, ok := st.RawGet(AreaLocal, "pair")
	if !ok || !strings.HasPrefix(raw, versionPrefix+"2:") {
		t.Fatalf("expected migrated versioned payload, got (%q, %v)", raw, ok)
	}

	// Reloading at same version decodes directly without migrate.
	ctx2, owner2 := rx.NewRootContext(WithStorage(context.Background(), st))
	defer owner2.Dispose()
	sig2 := LocalSignal(ctx2, "pair", customPair{},
		WithCodec[customPair](customPairCodec{}),
		WithVersion[customPair](2, func(oldVer int, raw string) (customPair, error) {
			t.Fatal("migrate should not be called when version matches")
			return customPair{}, nil
		}),
	)
	if got := sig2.Peek(); got.A != 7 || got.B != "migrated" {
		t.Fatalf("got %+v, want {7 migrated}", got)
	}
}

func TestSecurityAndQuotaFallback(t *testing.T) {
	ctx, st := testContext(t)
	sig := LocalSignal(ctx, "prefs", "default")

	var observedErr error
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observedErr = sig.Err(tr)
	})

	st.SetError(AreaLocal, ErrQuotaExceeded)
	sig.Set("updated-in-memory")

	if got := sig.Peek(); got != "updated-in-memory" {
		t.Fatalf("got %q, want %q", got, "updated-in-memory")
	}
	if !errors.Is(observedErr, ErrQuotaExceeded) {
		t.Fatalf("observedErr got %v, want ErrQuotaExceeded", observedErr)
	}

	// Clearing storage error allows subsequent writes to succeed and clears Err.
	st.SetError(AreaLocal, nil)
	sig.Set("persisted")
	if observedErr != nil {
		t.Fatalf("expected nil observedErr after recovery, got %v", observedErr)
	}
	if raw, ok := st.RawGet(AreaLocal, "prefs"); !ok || raw != "persisted" {
		t.Fatalf("got (%q, %v), want (%q, true)", raw, ok, "persisted")
	}
}

func TestCrossTabStorageEventNoEcho(t *testing.T) {
	ctx, st := testContext(t)
	sig := LocalSignal(ctx, "sync_key", "init")

	var updates []string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		updates = append(updates, sig.Get(tr))
	})

	// Simulate remote tab setting key.
	st.SimulateStorageEvent(AreaLocal, "sync_key", "from-other-tab", true)
	if got := sig.Peek(); got != "from-other-tab" {
		t.Fatalf("got %q, want %q", got, "from-other-tab")
	}

	// Simulate remote tab removing key.
	st.SimulateStorageEvent(AreaLocal, "sync_key", "", false)
	if got := sig.Peek(); got != "init" {
		t.Fatalf("got %q, want %q", got, "init")
	}
	if _, ok := st.RawGet(AreaLocal, "sync_key"); ok {
		t.Fatal("echo write-back occurred after remote remove")
	}
	if len(updates) != 3 {
		t.Fatalf("got %d reactive updates, want 3 (%v)", len(updates), updates)
	}
}

func TestOPFS(t *testing.T) {
	ctx, _ := testContext(t)

	if err := WriteFile(ctx, "/notes/todo.txt", []byte("buy milk")); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}
	if err := WriteFile(ctx, "a.bin", []byte{1, 2, 3}); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}

	data, err := ReadFile(ctx, "notes/todo.txt")
	if err != nil || !bytes.Equal(data, []byte("buy milk")) {
		t.Fatalf("ReadFile got (%q, %v), want (%q, nil)", data, err, "buy milk")
	}

	files, err := ListFiles(ctx)
	if err != nil || len(files) != 2 || files[0] != "a.bin" || files[1] != "notes/todo.txt" {
		t.Fatalf("ListFiles got (%v, %v)", files, err)
	}

	if err := RemoveFile(ctx, "a.bin"); err != nil {
		t.Fatalf("RemoveFile error: %v", err)
	}
	if _, err := ReadFile(ctx, "a.bin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
	if err := WriteFile(ctx, "", []byte("x")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("got %v, want ErrInvalidPath", err)
	}
}

func TestCookies(t *testing.T) {
	ctx, _ := testContext(t)

	if err := SetCookie(ctx, "session", "abc123", CookieOptions{
		Path:     "/",
		MaxAge:   3600,
		Secure:   true,
		SameSite: SameSiteLax,
	}); err != nil {
		t.Fatalf("SetCookie error: %v", err)
	}

	val, err := GetCookie(ctx, "session")
	if err != nil || val != "abc123" {
		t.Fatalf("GetCookie got (%q, %v), want (%q, nil)", val, err, "abc123")
	}

	if err := DeleteCookie(ctx, "session"); err != nil {
		t.Fatalf("DeleteCookie error: %v", err)
	}
	if _, err := GetCookie(ctx, "session"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}

	formatted := formatCookieString("k", "v", CookieOptions{
		Path:      "/",
		Domain:    "example.com",
		MaxAge:    60,
		HasMaxAge: true,
		Expires:   time.Unix(0, 0).UTC(),
		Secure:    true,
		SameSite:  SameSiteStrict,
	})
	if !strings.Contains(formatted, "SameSite=Strict") || !strings.Contains(formatted, "Secure") {
		t.Fatalf("unexpected cookie string: %q", formatted)
	}
	if parsed, ok := parseCookieHeader("foo=1; k=v; bar=2", "k"); !ok || parsed != "v" {
		t.Fatalf("parseCookieHeader got (%q, %v), want (%q, true)", parsed, ok, "v")
	}
}

func TestChildOwnerDisposeDoesNotWipeRuntimeRegistry(t *testing.T) {
	st := NewMemoryStorage()
	rootCtx, rootOwner := rx.NewRootContext(WithStorage(context.Background(), st))
	rt := rootOwner.Runtime()

	childA := rootOwner.NewChild()
	ctxA := rx.WithOwner(rootCtx, childA)

	childB := rootOwner.NewChild()
	ctxB := rx.WithOwner(rootCtx, childB)

	// Child A is the first owner in this Runtime to create a LocalSignal.
	_ = LocalSignal(ctxA, "branch_a", "a")
	sigB1 := LocalSignal(ctxB, "branch_b", "b-init")

	// Disposing child A must NOT evict the Runtime's registry while child B is alive.
	childA.Dispose()

	rtRegistriesMu.Lock()
	_, existsAfterChildA := rtRegistries[rt]
	rtRegistriesMu.Unlock()
	if !existsAfterChildA {
		t.Fatal("disposing childA wiped Runtime registry while sibling childB was active")
	}

	sigB2 := LocalSignal(ctxB, "branch_b", "b-init")
	if sigB2 != sigB1 {
		t.Fatal("surviving sibling LocalSignal lost shared registry instance after childA disposal")
	}

	st.SimulateStorageEvent(AreaLocal, "branch_b", "b-remote", true)
	if got := sigB1.Peek(); got != "b-remote" {
		t.Fatalf("surviving sibling signal got %q, want %q", got, "b-remote")
	}

	// Disposing the root owner disposes childB and cleans up the Runtime entry.
	rootOwner.Dispose()

	rtRegistriesMu.Lock()
	_, existsAfterRoot := rtRegistries[rt]
	rtRegistriesMu.Unlock()
	if existsAfterRoot {
		t.Fatal("expected Runtime registry to be cleaned up after all owners disposed")
	}
}

func TestApplyRemoteRemovalClearsErrorSignal(t *testing.T) {
	ctx, st := testContext(t)
	sig := LocalSignal(ctx, "counter", 10)

	var observedErr error
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observedErr = sig.Err(tr)
	})

	// Trigger a decode error via a corrupt remote value.
	st.SimulateStorageEvent(AreaLocal, "counter", "not-an-int", true)
	if observedErr == nil {
		t.Fatal("expected decode error after corrupt remote event")
	}

	// Remote key removal must reset to default AND clear errSig.
	st.SimulateStorageEvent(AreaLocal, "counter", "", false)
	if got := sig.Peek(); got != 10 {
		t.Fatalf("got value %d after remote removal, want default 10", got)
	}
	if observedErr != nil {
		t.Fatalf("expected nil Err after remote removal, got %v", observedErr)
	}
	if err := sig.Err(rx.Untracked()); err != nil {
		t.Fatalf("expected nil Untracked Err after remote removal, got %v", err)
	}
}
