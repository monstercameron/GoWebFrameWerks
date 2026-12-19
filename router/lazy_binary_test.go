package router

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type failingHandoffStore struct {
	err error
}

func (f failingHandoffStore) Get(string) (string, bool) { return "", false }
func (f failingHandoffStore) Set(string, string) error  { return f.err }
func (f failingHandoffStore) Delete(string)             {}

func findElements(n h.Node, tag string) []*view.ElementNode {
	var out []*view.ElementNode
	var walk func(item view.Item)
	walk = func(item view.Item) {
		switch v := item.(type) {
		case *view.ElementNode:
			if v.Tag == tag {
				out = append(out, v)
			}
			for _, child := range v.Items {
				walk(child)
			}
		case *view.FragmentNode:
			for _, child := range v.Items {
				walk(child)
			}
		}
	}
	walk(n)
	return out
}

func elemAttr(el *view.ElementNode, name string) (string, bool) {
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Name == name && a.Set {
			return a.Value, true
		}
	}
	return "", false
}

func TestValidateLazyBinaryURL(t *testing.T) {
	valid := []string{
		"/",
		"/admin/",
		"/admin/dashboard",
		"./scale/",
		"./scale/scale.wasm",
		"../admin/",
		"/scale/?tab=1#top",
		"./scale/?origin=/demos&theme=dark#bench",
		"../app.wasm?v=2",
	}
	for _, raw := range valid {
		got, err := ValidateLazyBinaryURL(raw)
		if err != nil {
			t.Errorf("ValidateLazyBinaryURL(%q) unexpected error: %v", raw, err)
			continue
		}
		if got != raw {
			t.Errorf("ValidateLazyBinaryURL(%q) = %q, want %q", raw, got, raw)
		}
	}

	invalid := []string{
		"",
		" ",
		" /admin/",
		"/admin/ ",
		"https://evil.com",
		"http://evil.com/scale/",
		"//evil.com",
		"///evil.com",
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"vbscript:msgbox(1)",
		`/\evil`,
		`\evil`,
		`./scale\evil`,
		"/admin\n",
		"/admin\r\nSet-Cookie: a=b",
		"/admin\x00",
		"\t/admin",
		"/admin\x7f",
		"evil.com/path",
		"scale/",
		".",
		"..",
	}
	for _, raw := range invalid {
		got, err := ValidateLazyBinaryURL(raw)
		if err == nil {
			t.Errorf("ValidateLazyBinaryURL(%q) = %q, want error", raw, got)
			continue
		}
		if code, ok := errcode.CodeOf(err); !ok || code != errcode.SecUnsafeURL {
			t.Errorf("ValidateLazyBinaryURL(%q) err code = (%q, %v), want %q", raw, code, ok, errcode.SecUnsafeURL)
		}
	}
}

func TestHandoffWireCodecEdgeCases(t *testing.T) {
	t.Run("empty map", func(t *testing.T) {
		raw := encodeHandoff(nil)
		if raw != "" {
			t.Fatalf("encodeHandoff(nil) = %q, want empty", raw)
		}
		decoded, ok := decodeHandoff(raw)
		if !ok || len(decoded) != 0 {
			t.Fatalf("decodeHandoff(%q) = (%v, %v), want empty map + true", raw, decoded, ok)
		}
	})

	t.Run("deterministic sorted output", func(t *testing.T) {
		m := map[string]string{
			"zeta":  "last",
			"alpha": "first",
			"mid":   "middle",
		}
		want := "5:alpha=5:first;3:mid=6:middle;4:zeta=4:last;"
		for i := 0; i < 20; i++ {
			if got := encodeHandoff(m); got != want {
				t.Fatalf("iter %d: encodeHandoff() = %q, want %q", i, got, want)
			}
		}
	})

	t.Run("unicode newlines delimiters and empty strings", func(t *testing.T) {
		in := map[string]string{
			"":              "",
			"empty_val":     "",
			"delims:=;":     "a=b:c;d",
			"multiline\r\n": "line1\nline2\r\nline3\x00end",
			"utf8_key_🌍":    "héllo 世界 🚀 :=;\n",
		}
		wire := encodeHandoff(in)
		out, ok := decodeHandoff(wire)
		if !ok {
			t.Fatalf("decodeHandoff(%q) returned ok=false", wire)
		}
		if len(out) != len(in) {
			t.Fatalf("decoded len = %d, want %d", len(out), len(in))
		}
		for k, wantV := range in {
			if gotV, exists := out[k]; !exists || gotV != wantV {
				t.Errorf("key %q: got (%q, %v), want (%q, true)", k, gotV, exists, wantV)
			}
		}
	})

	t.Run("corrupt payloads", func(t *testing.T) {
		corrupt := []string{
			"garbage",
			"1:a=1:b",
			"3:ab=1:x;",
			"1:a=5:xy;",
			"-1:a=1:b;",
			":a=1:b;",
			"1:a=:b;",
			"1:a=1:b;trailing",
			"1:a+1:b;",
			"9999999999999999999999999:a=1:b;",
			"1:a=9999999999999999999999999:b;",
		}
		for _, raw := range corrupt {
			if decoded, ok := decodeHandoff(raw); ok {
				t.Errorf("decodeHandoff(%q) = (%v, true), want ok=false", raw, decoded)
			}
		}
	})
}

func TestHandoffStoreReadWriteConsume(t *testing.T) {
	store := NewMemoryHandoffStore()
	ctx := WithHandoffStore(context.Background(), store)

	if err := WriteHandoff(ctx, "", map[string]string{"a": "1"}); err == nil {
		t.Fatal("WriteHandoff with empty key: expected error, got nil")
	}
	if _, ok := ReadHandoff(ctx, ""); ok {
		t.Fatal("ReadHandoff with empty key: expected false")
	}
	if _, ok := ConsumeHandoff(ctx, ""); ok {
		t.Fatal("ConsumeHandoff with empty key: expected false")
	}
	if _, ok := ReadHandoff(ctx, "missing"); ok {
		t.Fatal("ReadHandoff missing key: expected false")
	}

	want := map[string]string{
		"origin": "/benchmarks",
		"theme":  "light",
		"note":   "k=v:1;\n🌍",
	}
	if err := WriteHandoff(ctx, "fw:handoff:./scale/", want); err != nil {
		t.Fatalf("WriteHandoff error: %v", err)
	}

	// ReadHandoff is non-destructive.
	got1, ok := ReadHandoff(ctx, "fw:handoff:./scale/")
	if !ok {
		t.Fatal("ReadHandoff returned ok=false, want true")
	}
	if got1["origin"] != want["origin"] || got1["theme"] != want["theme"] || got1["note"] != want["note"] {
		t.Fatalf("ReadHandoff mismatch: got %v, want %v", got1, want)
	}

	// ConsumeHandoff returns data and deletes entry in one call.
	got2, ok := ConsumeHandoff(ctx, "fw:handoff:./scale/")
	if !ok {
		t.Fatal("ConsumeHandoff returned ok=false, want true")
	}
	if got2["origin"] != want["origin"] || got2["theme"] != want["theme"] || got2["note"] != want["note"] {
		t.Fatalf("ConsumeHandoff mismatch: got %v, want %v", got2, want)
	}
	if _, ok := ReadHandoff(ctx, "fw:handoff:./scale/"); ok {
		t.Fatal("ReadHandoff after ConsumeHandoff: expected false")
	}
	if _, ok := ConsumeHandoff(ctx, "fw:handoff:./scale/"); ok {
		t.Fatal("second ConsumeHandoff: expected false")
	}

	// Corrupt raw entry in store is rejected and cleared by ConsumeHandoff.
	_ = store.Set("corrupt-key", "not-valid-wire")
	if _, ok := ReadHandoff(ctx, "corrupt-key"); ok {
		t.Fatal("ReadHandoff on corrupt payload: expected false")
	}
	if _, ok := ConsumeHandoff(ctx, "corrupt-key"); ok {
		t.Fatal("ConsumeHandoff on corrupt payload: expected false")
	}
	if _, exists := store.Get("corrupt-key"); exists {
		t.Fatal("ConsumeHandoff should delete corrupt entry")
	}

	// Store write error propagates.
	boom := errors.New("quota exceeded")
	errCtx := WithHandoffStore(context.Background(), failingHandoffStore{err: boom})
	if err := WriteHandoff(errCtx, "k", map[string]string{"a": "b"}); !errors.Is(err, boom) {
		t.Fatalf("WriteHandoff error = %v, want %v", err, boom)
	}

	// Native without store returns false cleanly.
	if runtime.GOOS != "js" {
		if _, ok := ReadHandoff(context.Background(), "any"); ok {
			t.Fatal("ReadHandoff without native store: expected false")
		}
		if _, ok := ConsumeHandoff(context.Background(), "any"); ok {
			t.Fatal("ConsumeHandoff without native store: expected false")
		}
		if err := WriteHandoff(context.Background(), "any", map[string]string{"a": "1"}); err != nil {
			t.Fatalf("WriteHandoff without native store: unexpected error %v", err)
		}
	}
}

func TestPrefetchBinaryValidation(t *testing.T) {
	if err := PrefetchBinary("./scale/scale.wasm"); err != nil {
		t.Fatalf("PrefetchBinary valid URL error: %v", err)
	}
	// Repeat call is idempotent.
	if err := PrefetchBinary("./scale/scale.wasm"); err != nil {
		t.Fatalf("PrefetchBinary repeat call error: %v", err)
	}
	if err := PrefetchBinary("https://evil.com/app.wasm"); err == nil {
		t.Fatal("PrefetchBinary external URL: expected error, got nil")
	}
	if err := PrefetchBinary(`/\evil.wasm`); err == nil {
		t.Fatal("PrefetchBinary backslash URL: expected error, got nil")
	}
}

func TestLazyBinaryInvalidConfigSafeError(t *testing.T) {
	cases := []LazyBinaryConfig{
		{EntryURL: "https://evil.com/"},
		{EntryURL: "//evil.com/admin"},
		{EntryURL: "javascript:alert(1)"},
		{EntryURL: "./scale/", WasmURL: "https://evil.com/evil.wasm"},
		{EntryURL: ""},
	}
	for _, cfg := range cases {
		calledNav := false
		calledHandoff := false
		cfg.Navigate = func(context.Context, string) { calledNav = true }
		cfg.OnHandoff = func(context.Context, *Context) map[string]string {
			calledHandoff = true
			return map[string]string{"x": "1"}
		}

		ctx, owner := rx.NewRootContext(context.Background())
		page := LazyBinary(cfg)
		node := page(ctx, nil)
		owner.Dispose()

		if calledNav || calledHandoff {
			t.Errorf("invalid cfg %+v triggered callbacks (nav=%v, handoff=%v)", cfg, calledNav, calledHandoff)
		}
		if anchors := findElements(node, "a"); len(anchors) > 0 {
			t.Errorf("invalid cfg %+v unexpectedly rendered <a> link", cfg)
		}
		divs := findElements(node, "div")
		if len(divs) == 0 {
			t.Fatalf("invalid cfg %+v rendered no alert div", cfg)
		}
		if role, ok := elemAttr(divs[0], "role"); !ok || role != "alert" {
			t.Errorf("invalid cfg %+v alert role = (%q, %v), want alert", cfg, role, ok)
		}
	}
}

func TestLazyBinarySSRPreloadAndFallback(t *testing.T) {
	mux := New()
	mux.Handle("/scale", LazyBinary(LazyBinaryConfig{
		EntryURL: "./scale/",
		WasmURL:  "./scale/scale.wasm",
	}))
	mux.Handle("/admin", LazyBinary(LazyBinaryConfig{
		EntryURL: "/admin/",
		WasmURL:  "/admin/admin.wasm",
		Loading: func(_ context.Context, _ *Context) h.Node {
			return h.P(h.T("Booting Admin Binary..."))
		},
	}))

	// Default progressive-enhancement fallback + SSR preload link.
	res, err := mux.Resolve(context.Background(), "/scale")
	if err != nil {
		t.Fatalf("Resolve(/scale) error: %v", err)
	}
	node, err := res.Render(context.Background())
	if err != nil {
		t.Fatalf("Render(/scale) error: %v", err)
	}
	anchors := findElements(node, "a")
	if len(anchors) != 1 {
		t.Fatalf("got %d <a> elements, want 1", len(anchors))
	}
	if href, ok := elemAttr(anchors[0], "href"); !ok || href != "./scale/" {
		t.Fatalf("anchor href = (%q, %v), want ./scale/", href, ok)
	}
	if !isWasmRuntime {
		links := findElements(node, "link")
		if len(links) != 1 {
			t.Fatalf("SSR got %d <link> elements, want 1", len(links))
		}
		if rel, _ := elemAttr(links[0], "rel"); rel != "preload" {
			t.Fatalf("link rel = %q, want preload", rel)
		}
		if as, _ := elemAttr(links[0], "as"); as != "fetch" {
			t.Fatalf("link as = %q, want fetch", as)
		}
		if co, _ := elemAttr(links[0], "crossorigin"); co != "anonymous" {
			t.Fatalf("link crossorigin = %q, want anonymous", co)
		}
		if href, _ := elemAttr(links[0], "href"); href != "./scale/scale.wasm" {
			t.Fatalf("link href = %q, want ./scale/scale.wasm", href)
		}
	}

	// Custom Loading fallback node.
	res2, err := mux.Resolve(context.Background(), "/admin")
	if err != nil {
		t.Fatalf("Resolve(/admin) error: %v", err)
	}
	node2, err := res2.Render(context.Background())
	if err != nil {
		t.Fatalf("Render(/admin) error: %v", err)
	}
	ps := findElements(node2, "p")
	if len(ps) != 1 {
		t.Fatalf("custom Loading: got %d <p> elements, want 1", len(ps))
	}
	if len(findElements(node2, "a")) != 0 {
		t.Fatal("custom Loading should replace default <a> fallback")
	}
}

func TestLazyBinaryEffectHandoffAndNavigateLifecycle(t *testing.T) {
	store := NewMemoryHandoffStore()
	var navigated []string

	mux := New()
	mux.Handle("/scale/{tab}", LazyBinary(LazyBinaryConfig{
		EntryURL: "./scale/",
		WasmURL:  "./scale/scale.wasm",
		OnHandoff: func(_ context.Context, rc *Context) map[string]string {
			return map[string]string{
				"origin": rc.Path(rx.Untracked()),
				"tab":    rc.PeekPathValue("tab"),
			}
		},
		Navigate: func(_ context.Context, target string) {
			navigated = append(navigated, target)
		},
	}))

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	ctx = WithHandoffStore(ctx, store)

	res, err := mux.Resolve(ctx, "/scale/memory")
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	if _, err := res.Render(ctx); err != nil {
		t.Fatalf("Render error: %v", err)
	}

	if len(navigated) != 1 || navigated[0] != "./scale/" {
		t.Fatalf("navigated = %v, want [./scale/]", navigated)
	}

	// Default HandoffKey is "fw:handoff:" + EntryURL.
	got, ok := ConsumeHandoff(ctx, "fw:handoff:./scale/")
	if !ok {
		t.Fatal("ConsumeHandoff(default key) returned ok=false")
	}
	if got["origin"] != "/scale/memory" || got["tab"] != "memory" {
		t.Fatalf("handoff = %v, want origin=/scale/memory tab=memory", got)
	}

	// Custom HandoffKey override.
	customNav := ""
	customPage := LazyBinary(LazyBinaryConfig{
		EntryURL:   "/reports/?view=q4#summary",
		HandoffKey: "custom:reports",
		OnHandoff: func(_ context.Context, _ *Context) map[string]string {
			return map[string]string{"theme": "dark"}
		},
		Navigate: func(_ context.Context, target string) {
			customNav = target
		},
	})
	_ = customPage(ctx, nil)
	if customNav != "/reports/?view=q4#summary" {
		t.Fatalf("customNav = %q, want /reports/?view=q4#summary", customNav)
	}
	customData, ok := ConsumeHandoff(ctx, "custom:reports")
	if !ok || customData["theme"] != "dark" {
		t.Fatalf("custom handoff = (%v, %v), want theme=dark", customData, ok)
	}
	if !strings.HasPrefix(defaultHandoffKeyPrefix, "fw:handoff:") {
		t.Fatalf("unexpected default prefix %q", defaultHandoffKeyPrefix)
	}
}

func TestMemoryHandoffStoreMultipleKeysAndZeroValue(t *testing.T) {
	store := NewMemoryHandoffStore()
	if err := store.Set("k1", "v1"); err != nil {
		t.Fatalf("Set k1: %v", err)
	}
	if err := store.Set("k2", "v2"); err != nil {
		t.Fatalf("Set k2: %v", err)
	}
	if v, ok := store.Get("k1"); !ok || v != "v1" {
		t.Fatalf("Get(k1) = (%q, %v), want (v1, true)", v, ok)
	}
	if v, ok := store.Get("k2"); !ok || v != "v2" {
		t.Fatalf("Get(k2) = (%q, %v), want (v2, true)", v, ok)
	}

	// Zero-value memoryHandoffStore lazily initializes its map on Set.
	var zero memoryHandoffStore
	if err := zero.Set("a", "1"); err != nil {
		t.Fatalf("zero.Set(a): %v", err)
	}
	if err := zero.Set("b", "2"); err != nil {
		t.Fatalf("zero.Set(b): %v", err)
	}
	if v, ok := zero.Get("a"); !ok || v != "1" {
		t.Fatalf("zero.Get(a) = (%q, %v), want (1, true)", v, ok)
	}
	if v, ok := zero.Get("b"); !ok || v != "2" {
		t.Fatalf("zero.Get(b) = (%q, %v), want (2, true)", v, ok)
	}
}
