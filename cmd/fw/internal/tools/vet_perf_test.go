package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunPerfVetFlagsAllFiveScalingTrapsWithPatches(t *testing.T) {
	dir := t.TempDir()
	src := `package appui

import (
	"context"
	"sort"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type fakeCol struct{}
func (fakeCol) Put(x int) {}

func badPatterns(ctx context.Context, list *rx.KeyedList[int, int], derived *rx.KeyedList[int, int], taskCol fakeCol, items []int) int {
	// 1. PeekAll()[i]
	v := list.PeekAll()[0]

	// 2. sort.SliceStable in Wasm/shared code
	sort.SliceStable(items, func(i, j int) bool { return items[i] < items[j] })

	// 3 & 4. All(t) and SetAll inside WatchSync
	rx.WatchSync(ctx, func(t *rx.Track) {
		rows := list.All(t)
		derived.SetAll(rows)
	})

	// 5. Collection.Put inside loop
	for _, it := range items {
		taskCol.Put(it)
	}
	return v
}
`
	if err := os.WriteFile(filepath.Join(dir, "bad.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := RunPerfVet(dir)
	if err != nil {
		t.Fatalf("RunPerfVet() err = %v", err)
	}
	wantCodes := map[string]int{
		"FW-VET-LIST-FULL-COPY":    2, // PeekAll()[0] + list.All(t)
		"FW-VET-WASM-REFLECT-SORT": 1,
		"FW-VET-WATCHSYNC-REBUILD": 1,
		"FW-VET-IDB-PUT-LOOP":      1,
	}
	gotCodes := make(map[string]int)
	for _, d := range res.Diagnostics {
		gotCodes[d.Code]++
		if d.Patch == nil || d.Patch.Old == "" || d.Patch.New == "" || d.Patch.Explanation == "" {
			t.Errorf("diagnostic %s missing machine-readable Patch: %+v", d.Code, d)
		}
		if d.Severity != "warning" {
			t.Errorf("diagnostic %s severity = %q, want warning", d.Code, d.Severity)
		}
	}
	for code, want := range wantCodes {
		if gotCodes[code] != want {
			t.Errorf("code %s count = %d, want %d (all diags: %+v)", code, gotCodes[code], want, res.Diagnostics)
		}
	}
}

func TestTWVetDiagnosticIncludesSuggestedPatchOnTypo(t *testing.T) {
	dir := t.TempDir()
	src := `package appui

import "github.com/monstercameron/GoWebFrameWerks/css/tw"

var _ = tw.Class("flx items-center")
`
	if err := os.WriteFile(filepath.Join(dir, "typo.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := RunTWVet(dir)
	if err != nil {
		t.Fatalf("RunTWVet() err = %v", err)
	}
	if len(res.Diagnostics) != 1 {
		t.Fatalf("expected 1 diagnostic, got %+v", res.Diagnostics)
	}
	d := res.Diagnostics[0]
	if d.Patch == nil || d.Patch.Old != "flx" || !strings.Contains(d.Patch.New, "flex") {
		t.Fatalf("expected SuggestedPatch replacing flx -> flex, got %+v", d.Patch)
	}
}
