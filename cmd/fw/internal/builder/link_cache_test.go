package builder

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestComputeLinkCacheKeyDeterminismAndSensitivity(t *testing.T) {
	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "go.mod"), []byte("module example.com/app\ngo 1.25\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "go.sum"), []byte("sum v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	k1, err := ComputeLinkCacheKey(proj, []string{"b", "a"}, "prod", "go1.25.0")
	if err != nil {
		t.Fatalf("ComputeLinkCacheKey failed: %v", err)
	}
	// Reordered + duplicated tags produce identical key.
	k2, err := ComputeLinkCacheKey(proj, []string{"a", "b", "a"}, "prod", "go1.25.0")
	if err != nil {
		t.Fatal(err)
	}
	if k1 != k2 || len(k1) != 64 {
		t.Fatalf("expected identical 64-char sha256 keys, got %q and %q", k1, k2)
	}

	// Changing profile, goVersion, or tags changes the key.
	kProd, _ := ComputeLinkCacheKey(proj, []string{"a", "b"}, "dev", "go1.25.0")
	kGo, _ := ComputeLinkCacheKey(proj, []string{"a", "b"}, "prod", "go1.25.1")
	kTag, _ := ComputeLinkCacheKey(proj, []string{"a"}, "prod", "go1.25.0")
	if kProd == k1 || kGo == k1 || kTag == k1 {
		t.Fatalf("expected distinct keys when profile/goVersion/tags differ")
	}

	// Test files and ignored dirs must NOT affect the key.
	if err := os.WriteFile(filepath.Join(proj, "main_test.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proj, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "dist", "gen.go"), []byte("package dist\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kIgnore, err := ComputeLinkCacheKey(proj, []string{"a", "b"}, "prod", "go1.25.0")
	if err != nil {
		t.Fatal(err)
	}
	if kIgnore != k1 {
		t.Fatalf("expected test/dist files not to change key: got %q want %q", kIgnore, k1)
	}

	// Modifying non-test .go source MUST change the key.
	if err := os.WriteFile(filepath.Join(proj, "main.go"), []byte("package main\nfunc main() { println(1) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kMod, err := ComputeLinkCacheKey(proj, []string{"a", "b"}, "prod", "go1.25.0")
	if err != nil {
		t.Fatal(err)
	}
	if kMod == k1 {
		t.Fatalf("expected source modification to change key")
	}
}

func TestLinkCachePutGetSidecarsAndLRUEviction(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), ".fw", "link-cache")
	workDir := t.TempDir()

	// Default constructor check.
	defCache := NewLinkCache("", 0)
	if defCache.MaxBytes != DefaultLinkCacheMaxBytes || defCache.Dir == "" {
		t.Fatalf("unexpected default LinkCache: %+v", defCache)
	}

	// Budget holds 2 entries of 50 bytes each (100 bytes), evicting oldest on 3rd.
	cache := NewLinkCache(cacheDir, 100)

	makeArtifact := func(name string, payload []byte) string {
		p := filepath.Join(workDir, name+".wasm")
		if err := os.WriteFile(p, payload, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Entry A with sidecars (.gz, .br, .sym): total 40 + 5 + 3 + 2 = 50 bytes.
	srcA := makeArtifact("a", make([]byte, 40))
	if err := os.WriteFile(srcA+".gz", []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcA+".br", []byte("123"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcA+".sym", []byte("12"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cache.Put("keyA", srcA); err != nil {
		t.Fatalf("Put keyA failed: %v", err)
	}

	// Entry B: 50 bytes.
	srcB := makeArtifact("b", make([]byte, 50))
	if err := cache.Put("keyB", srcB); err != nil {
		t.Fatalf("Put keyB failed: %v", err)
	}

	// Backdate keyB to older than keyA, then Get(keyA) so keyA stays hot and keyB is LRU.
	oldTime := time.Now().Add(-2 * time.Hour)
	dirB := filepath.Join(cacheDir, "keyB")
	_ = os.Chtimes(filepath.Join(dirB, linkCacheMainFile), oldTime, oldTime)
	_ = os.Chtimes(dirB, oldTime, oldTime)

	dirA := filepath.Join(cacheDir, "keyA")
	olderA := time.Now().Add(-3 * time.Hour)
	_ = os.Chtimes(filepath.Join(dirA, linkCacheMainFile), olderA, olderA)
	_ = os.Chtimes(filepath.Join(dirA, linkCacheMainFile+".gz"), olderA, olderA)
	_ = os.Chtimes(filepath.Join(dirA, linkCacheMainFile+".br"), olderA, olderA)
	_ = os.Chtimes(filepath.Join(dirA, linkCacheMainFile+".sym"), olderA, olderA)
	_ = os.Chtimes(dirA, olderA, olderA)

	dstA := filepath.Join(workDir, "out", "app.wasm")
	hit, err := cache.Get("keyA", dstA)
	if err != nil || !hit {
		t.Fatalf("expected Get(keyA) hit, got hit=%v err=%v", hit, err)
	}
	// Verify sidecars restored.
	for ext, want := range map[string]string{".gz": "12345", ".br": "123", ".sym": "12"} {
		got, err := os.ReadFile(dstA + ext)
		if err != nil {
			t.Fatalf("missing restored sidecar %s: %v", ext, err)
		}
		if string(got) != want {
			t.Errorf("sidecar %s = %q, want %q", ext, string(got), want)
		}
	}

	// Put keyC (50 bytes) -> total 150 > 100 -> must evict keyB (oldest), keep keyA and keyC.
	srcC := makeArtifact("c", make([]byte, 50))
	if err := cache.Put("keyC", srcC); err != nil {
		t.Fatalf("Put keyC failed: %v", err)
	}

	stats := cache.Stats()
	if stats.Entries != 2 || stats.TotalBytes != 100 {
		t.Fatalf("expected 2 entries / 100 bytes after LRU eviction, got %+v", stats)
	}

	hitB, err := cache.Get("keyB", filepath.Join(workDir, "out", "b.wasm"))
	if err != nil || hitB {
		t.Fatalf("expected keyB to be evicted, got hit=%v err=%v", hitB, err)
	}
	hitA, err := cache.Get("keyA", filepath.Join(workDir, "out", "a2.wasm"))
	if err != nil || !hitA {
		t.Fatalf("expected hot keyA to survive eviction, got hit=%v err=%v", hitA, err)
	}
	hitC, err := cache.Get("keyC", filepath.Join(workDir, "out", "c.wasm"))
	if err != nil || !hitC {
		t.Fatalf("expected newly inserted keyC to exist, got hit=%v err=%v", hitC, err)
	}

	// Path traversal key must be rejected.
	if _, err := cache.Get("../escape", dstA); err == nil {
		t.Fatalf("expected traversal key to be rejected on Get")
	}
	if err := cache.Put("../escape", srcC); err == nil {
		t.Fatalf("expected traversal key to be rejected on Put")
	}
}
