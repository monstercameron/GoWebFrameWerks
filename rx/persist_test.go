package rx

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/rxinternal"
)

func TestPersistNoForbiddenImports(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "persist.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse persist.go imports: %v", err)
	}
	forbidden := map[string]bool{
		"encoding/json":    true,
		"encoding/json/v2": true,
		"fmt":              true,
		"reflect":          true,
	}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			t.Fatalf("unquote import %q: %v", imp.Path.Value, err)
		}
		if forbidden[path] {
			t.Fatalf("persist.go must not import %q", path)
		}
	}
}

func TestPersistBagRoundTripAndEscaping(t *testing.T) {
	bag := NewPersistBag()
	bag.SetRaw("z_plain", "hello world")
	bag.SetRaw("a_script", `</script><script>alert(1)&"x"\y`+"\n\t\r\b\f\x01\u2028\u2029")
	bag.SetRaw("m_unicode", "café 🚀 日本語")
	bag.SetRaw("empty", "")

	wire := bag.EncodeWire()
	// Deterministic sorted key order.
	idxA := strings.Index(wire, `"a_script"`)
	idxE := strings.Index(wire, `"empty"`)
	idxM := strings.Index(wire, `"m_unicode"`)
	idxZ := strings.Index(wire, `"z_plain"`)
	if !(idxA < idxE && idxE < idxM && idxM < idxZ) {
		t.Fatalf("EncodeWire keys not sorted: %s", wire)
	}
	for _, bad := range []string{"<", ">", "&", "</script", "\u2028", "\u2029"} {
		if strings.Contains(wire, bad) {
			t.Fatalf("EncodeWire leaked unescaped %q in %s", bad, wire)
		}
	}

	dst := NewPersistBag()
	if err := dst.DecodeWire(wire); err != nil {
		t.Fatalf("DecodeWire failed: %v", err)
	}
	if dst.Len() != 4 {
		t.Fatalf("dst.Len() = %d, want 4", dst.Len())
	}
	for k, want := range bag.Entries() {
		got, ok := dst.GetRaw(k)
		if !ok || got != want {
			t.Fatalf("key %q: got (%q, %v), want (%q, true)", k, got, ok, want)
		}
	}

	// Empty wire object decodes cleanly.
	empty := NewPersistBag()
	if err := empty.DecodeWire("  { }  "); err != nil {
		t.Fatalf("DecodeWire empty object failed: %v", err)
	}
	if empty.Len() != 0 {
		t.Fatalf("empty.Len() = %d, want 0", empty.Len())
	}

	// Surrogate pair decoding (U+1F680 🚀 = \ud83d\ude80).
	surr := NewPersistBag()
	if err := surr.DecodeWire(`{"rocket":"\ud83d\ude80","slash":"a\/b"}`); err != nil {
		t.Fatalf("DecodeWire surrogate pair failed: %v", err)
	}
	if v, _ := surr.GetRaw("rocket"); v != "🚀" {
		t.Fatalf("rocket = %q, want 🚀", v)
	}
	if v, _ := surr.GetRaw("slash"); v != "a/b" {
		t.Fatalf("slash = %q, want a/b", v)
	}
}

func TestPersistBagDecodeWireRejectsInvalid(t *testing.T) {
	badInputs := []string{
		"",
		"[]",
		`{"a":123}`,
		`{"a":true}`,
		`{"a":null}`,
		`{"a":"b",}`,
		`{"a":"b"} trailing`,
		`{"a":"unterminated`,
		`{"a":"\q"}`,
		`{"a":"\u123"}`,
		"{\"a\":\"raw\nnewline\"}",
		`{a:"b"}`,
		`{"a" "b"}`,
	}
	for _, in := range badInputs {
		bag := NewPersistBag()
		bag.SetRaw("keep", "ok")
		if err := bag.DecodeWire(in); err == nil {
			t.Fatalf("DecodeWire(%q) succeeded, want error", in)
		}
		if bag.Len() != 1 {
			t.Fatalf("DecodeWire(%q) mutated bag on error: len=%d", in, bag.Len())
		}
	}
}

func TestPersistBagNilSafetyAndConcurrency(t *testing.T) {
	var nilBag *PersistBag
	nilBag.SetRaw("k", "v")
	if v, ok := nilBag.GetRaw("k"); ok || v != "" {
		t.Fatalf("nil GetRaw = (%q, %v), want (\"\", false)", v, ok)
	}
	if nilBag.Len() != 0 || nilBag.Entries() != nil || nilBag.EncodeWire() != "{}" {
		t.Fatal("nil bag methods did not return safe zero values")
	}
	if err := nilBag.DecodeWire(`{}`); err == nil {
		t.Fatal("nil DecodeWire should return error")
	}

	bag := NewPersistBag()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			k := "k" + strconv.Itoa(id)
			for j := 0; j < 50; j++ {
				bag.SetRaw(k, strconv.Itoa(j))
				_, _ = bag.GetRaw(k)
				_ = bag.Len()
				_ = bag.EncodeWire()
			}
		}(i)
	}
	wg.Wait()
	if bag.Len() != 16 {
		t.Fatalf("bag.Len() = %d, want 16", bag.Len())
	}
}

func TestPersistHitMissAndBuiltInCodecs(t *testing.T) {
	// SSR phase: miss calls load() and populates the bag.
	ssrBag := NewPersistBag()
	ssrCtx := WithPersistBag(context.Background(), ssrBag)

	ssrLoads := 0
	s, hit, err := PersistString(ssrCtx, "greeting", func() (string, error) {
		ssrLoads++
		return "hello", nil
	})
	if err != nil || hit || s != "hello" || ssrLoads != 1 {
		t.Fatalf("SSR greeting: val=%q hit=%v err=%v loads=%d", s, hit, err, ssrLoads)
	}

	n, hit, err := Persist(ssrCtx, "count", IntPersistCodec, func() (int, error) {
		return 42, nil
	})
	if err != nil || hit || n != 42 {
		t.Fatalf("SSR count: val=%d hit=%v err=%v", n, hit, err)
	}

	okFlag, hit, err := Persist(ssrCtx, "ready", BoolPersistCodec, func() (bool, error) {
		return true, nil
	})
	if err != nil || hit || !okFlag {
		t.Fatalf("SSR ready: val=%v hit=%v err=%v", okFlag, hit, err)
	}

	// Simulate HTML wire transfer to client hydration.
	wire := ssrBag.EncodeWire()
	clientBag := NewPersistBag()
	if err := clientBag.DecodeWire(wire); err != nil {
		t.Fatalf("client DecodeWire: %v", err)
	}
	clientCtx := WithPersistBag(context.Background(), clientBag)

	clientLoads := 0
	s2, hit2, err := PersistString(clientCtx, "greeting", func() (string, error) {
		clientLoads++
		return "SHOULD_NOT_RUN", nil
	})
	if err != nil || !hit2 || s2 != "hello" || clientLoads != 0 {
		t.Fatalf("client greeting: val=%q hit=%v err=%v loads=%d", s2, hit2, err, clientLoads)
	}

	n2, hit2, err := Persist(clientCtx, "count", IntPersistCodec, func() (int, error) {
		clientLoads++
		return -1, nil
	})
	if err != nil || !hit2 || n2 != 42 || clientLoads != 0 {
		t.Fatalf("client count: val=%d hit=%v err=%v loads=%d", n2, hit2, err, clientLoads)
	}

	b2, hit2, err := Persist(clientCtx, "ready", BoolPersistCodec, func() (bool, error) {
		clientLoads++
		return false, nil
	})
	if err != nil || !hit2 || !b2 || clientLoads != 0 {
		t.Fatalf("client ready: val=%v hit=%v err=%v loads=%d", b2, hit2, err, clientLoads)
	}

	// Loader error is returned without storing into the bag.
	boom := errors.New("boom")
	_, hit, err = PersistString(ssrCtx, "fail", func() (string, error) {
		return "", boom
	})
	if !errors.Is(err, boom) || hit {
		t.Fatalf("expected boom error with hit=false, got hit=%v err=%v", hit, err)
	}
	if _, exists := ssrBag.GetRaw("fail"); exists {
		t.Fatal("failed load must not be persisted in bag")
	}

	// No bag in context still calls load() cleanly.
	v, hit, err := PersistString(context.Background(), "plain", func() (string, error) {
		return "fresh", nil
	})
	if err != nil || hit || v != "fresh" {
		t.Fatalf("no-bag PersistString: val=%q hit=%v err=%v", v, hit, err)
	}

	// Corrupt stored value returns decode error without calling load().
	clientBag.SetRaw("bad_int", "not-an-int")
	_, hit, err = Persist(clientCtx, "bad_int", IntPersistCodec, func() (int, error) {
		t.Fatal("load must not run on corrupt persisted key")
		return 0, nil
	})
	if err == nil || hit {
		t.Fatalf("expected decode error with hit=false, got hit=%v err=%v", hit, err)
	}

	// Nil loader returns error on miss.
	if _, _, err := PersistString(context.Background(), "missing", nil); err == nil {
		t.Fatal("expected error for nil loader")
	}
}

func TestPersistLazySourceDecodeErrorAndPrecedence(t *testing.T) {
	// Valid lazy wire payload decodes on first Persist / PersistBagFromContext call.
	src := &rxinternal.LazyPersistSource{
		Raw: `{"user":"Grace Hopper","count":"7"}`,
	}
	ctx := rxinternal.WithLazyPersistSource(context.Background(), src)
	if src.Decoded != nil {
		t.Fatal("expected lazy source to remain undecoded until accessed")
	}
	user, hit, err := PersistString(ctx, "user", func() (string, error) {
		t.Fatal("load must not run on lazy persist cache hit")
		return "", nil
	})
	if err != nil || !hit || user != "Grace Hopper" {
		t.Fatalf("lazy PersistString: val=%q hit=%v err=%v", user, hit, err)
	}
	n, hit, err := Persist(ctx, "count", IntPersistCodec, func() (int, error) {
		t.Fatal("load must not run on second lazy persist hit")
		return 0, nil
	})
	if err != nil || !hit || n != 7 {
		t.Fatalf("lazy Persist int: val=%d hit=%v err=%v", n, hit, err)
	}

	// Explicit WithPersistBag takes precedence over LazyPersistSource.
	override := NewPersistBag()
	override.SetRaw("user", "Override")
	overCtx := WithPersistBag(ctx, override)
	got, hit, err := PersistString(overCtx, "user", func() (string, error) {
		t.Fatal("load must not run with override bag")
		return "", nil
	})
	if err != nil || !hit || got != "Override" {
		t.Fatalf("override PersistString: val=%q hit=%v err=%v", got, hit, err)
	}

	// Corrupt lazy payload invokes OnError once and falls back to loader.
	errCount := 0
	badSrc := &rxinternal.LazyPersistSource{
		Raw: `{corrupt`,
		OnError: func(err error) {
			if err != nil {
				errCount++
			}
		},
	}
	badCtx := rxinternal.WithLazyPersistSource(context.Background(), badSrc)
	v, hit, err := PersistString(badCtx, "k", func() (string, error) {
		return "fallback", nil
	})
	if err != nil || hit || v != "fallback" {
		t.Fatalf("corrupt lazy PersistString: val=%q hit=%v err=%v", v, hit, err)
	}
	if _, ok := PersistBagFromContext(badCtx); ok {
		t.Fatal("expected PersistBagFromContext false for corrupt lazy source")
	}
	if errCount != 1 {
		t.Fatalf("expected OnError called once, got %d", errCount)
	}
}
