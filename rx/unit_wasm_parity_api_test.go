//go:build !js || !wasm

package rx

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// TestExportedAPISurfaceParityNativeVsWasm compares `go doc -all` output on
// native vs GOOS=js GOARCH=wasm for all six packages in the wasm-parity slice.
// Only the explicitly documented Wasm-only escape hatches (ElRef.JS and
// Event.Raw in package h) are permitted to differ.
func TestExportedAPISurfaceParityNativeVsWasm(t *testing.T) {
	rootDir, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	cases := []struct {
		pkg        string
		allowAdded []string
	}{
		{pkg: "./rx"},
		{
			pkg: "./h",
			allowAdded: []string{
				"func (r *ElRef) JS() (js.Value, bool)",
				"JS returns the underlying js.Value for this mounted element on js/wasm.",
				"func (e Event) Raw() (js.Value, bool)",
				"Raw returns the underlying browser DOM Event js.Value on js/wasm.",
			},
		},
		{pkg: "./css"},
		{pkg: "./router"},
		{pkg: "./sanitize"},
		{pkg: "./validate"},
	}

	for _, tc := range cases {
		t.Run(tc.pkg, func(t *testing.T) {
			nat := runGoDoc(t, rootDir, tc.pkg, false)
			wasm := runGoDoc(t, rootDir, tc.pkg, true)

			natLines := nonEmptyTrimmedLines(nat)
			wasmLines := nonEmptyTrimmedLines(wasm)

			removed, added := diffMultiset(natLines, wasmLines)
			if len(removed) > 0 {
				t.Errorf("%s: symbols present on native but missing on js/wasm:\n%s", tc.pkg, strings.Join(removed, "\n"))
			}

			var unexpected []string
			for _, line := range added {
				if !slices.Contains(tc.allowAdded, line) {
					unexpected = append(unexpected, line)
				}
			}
			if len(unexpected) > 0 {
				t.Errorf("%s: unexpected js/wasm-only exported declarations:\n%s", tc.pkg, strings.Join(unexpected, "\n"))
			}
			for _, req := range tc.allowAdded {
				if !slices.Contains(added, req) {
					t.Errorf("%s: expected documented js/wasm-only line missing: %q", tc.pkg, req)
				}
			}
		})
	}
}

func runGoDoc(t *testing.T, dir, pkg string, wasm bool) string {
	t.Helper()
	cmd := exec.Command("go", "doc", "-all", pkg)
	cmd.Dir = dir
	env := make([]string, 0, len(os.Environ())+2)
	for _, entry := range os.Environ() {
		k, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(k, "GOOS") || strings.EqualFold(k, "GOARCH") {
			continue
		}
		env = append(env, entry)
	}
	if wasm {
		env = append(env, "GOOS=js", "GOARCH=wasm")
	}
	cmd.Env = env

	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("go doc -all %s (wasm=%v) failed: %v\n%s", pkg, wasm, err, errBuf.String())
	}
	return out.String()
}

func nonEmptyTrimmedLines(s string) []string {
	raw := strings.Split(s, "\n")
	out := make([]string, 0, len(raw))
	for _, line := range raw {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func diffMultiset(a, b []string) (onlyA, onlyB []string) {
	counts := make(map[string]int, len(a))
	for _, s := range a {
		counts[s]++
	}
	for _, s := range b {
		if counts[s] > 0 {
			counts[s]--
		} else {
			onlyB = append(onlyB, s)
		}
	}
	for _, s := range a {
		if counts[s] > 0 {
			onlyA = append(onlyA, s)
			counts[s]--
		}
	}
	return onlyA, onlyB
}

func TestNativeAtomicsAndLocksMatchWasmContract(t *testing.T) {
	var u atomicUint64
	u.Store(math.MaxUint64)
	if got := u.Add(1); got != 0 {
		t.Fatalf("atomicUint64 wrap = %v, want %v", got, uint64(0))
	}

	var i64 atomicInt64
	i64.Store(math.MaxInt64)
	if got := i64.Add(1); got != math.MinInt64 {
		t.Fatalf("atomicInt64 wrap = %v, want %v", got, int64(math.MinInt64))
	}

	var i32 atomicInt32
	i32.Store(math.MinInt32)
	if got := i32.Add(-1); got != math.MaxInt32 {
		t.Fatalf("atomicInt32 wrap = %v, want %v", got, int32(math.MaxInt32))
	}

	var b atomicBool
	if !b.CompareAndSwap(false, true) || b.CompareAndSwap(false, true) || !b.Load() {
		t.Fatalf("atomicBool CAS sequence failed: got %v, want %v", b.Load(), true)
	}

	var p atomicPointer[int]
	x, y := 1, 2
	if old := p.Swap(&x); old != nil {
		t.Fatalf("first Swap = %v, want nil", old)
	}
	if old := p.Swap(&y); old != &x {
		t.Fatalf("second Swap = %v, want &x", old)
	}
	p.Store(nil)
	if got := p.Load(); got != nil {
		t.Fatalf("Load after Store(nil) = %v, want nil", got)
	}

	// Verify native mutexes actually serialize concurrent updates.
	var (
		mu      mutex
		rw      rwMutex
		countMu int
		countRW int
		wg      sync.WaitGroup
	)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				mu.Lock()
				countMu++
				mu.Unlock()
				rw.Lock()
				countRW++
				rw.Unlock()
				rw.RLock()
				_ = countRW
				rw.RUnlock()
			}
		}()
	}
	wg.Wait()
	if countMu != 800 || countRW != 800 {
		t.Fatalf("counts = (%v, %v), want (800, 800)", countMu, countRW)
	}
}
