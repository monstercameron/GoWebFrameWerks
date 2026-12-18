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

func TestRunPerfVetCatchesShortVarIDBPutInLoop(t *testing.T) {
	dir := t.TempDir()
	src := `package appui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
	idbsync "github.com/monstercameron/GoWebFrameWerks/web/storage/idb/sync"
)

type cacheHelper struct{}
func (cacheHelper) Put(ctx context.Context, v int) {}

func badShortNames(ctx context.Context, db *idb.DB, items []int, x *idb.Collection[int], cache cacheHelper) {
	c := idb.NewCollection(ctx, db, idb.CollectionOptions[int]{})
	for _, item := range items {
		c.Put(ctx, item)
	}
	for _, item := range items {
		c.Put(item)
	}
	k := idb.NewKeyedCollection[string, int](ctx, db, idb.KeyedCollectionOptions[string, int]{})
	for _, item := range items {
		k.Put(item)
	}
	s := idbsync.NewSyncedList[int](ctx, db)
	for _, item := range items {
		s.Put(item)
	}
	for _, item := range items {
		x.Put(item)
	}
	var z interface{ Put(context.Context, int) }
	for _, item := range items {
		z.Put(ctx, item)
	}
	// Must NOT flag cache helper.
	for _, item := range items {
		cache.Put(ctx, item)
	}
}
`
	if err := os.WriteFile(filepath.Join(dir, "idb_loop.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := RunPerfVet(dir)
	if err != nil {
		t.Fatalf("RunPerfVet() err = %v", err)
	}
	count := 0
	for _, d := range res.Diagnostics {
		if d.Code == "FW-VET-IDB-PUT-LOOP" {
			count++
		}
	}
	if count != 6 {
		t.Fatalf("expected 6 FW-VET-IDB-PUT-LOOP diagnostics (c.Put x2, k.Put, s.Put, x.Put, z.Put; not cache.Put), got %d:\n%+v", count, res.Diagnostics)
	}
}

func TestShouldSkipBuildTagSourceForGo(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		skipGo127 bool
		wantSkip  bool
	}{
		{"fwexp positive", "//go:build fwexp\n\npackage p\n", false, true},
		{"fwexp and go1.27 on 1.27", "//go:build fwexp && go1.27\n\npackage p\n", false, true},
		{"fwexp and go1.27 on 1.25", "//go:build fwexp && go1.27\n\npackage p\n", true, true},
		{"negated fwexp", "//go:build !fwexp\n\npackage p\n", true, false},
		{"go1.27 on 1.25", "//go:build go1.27\n\npackage p\n", true, true},
		{"go1.27 on 1.27", "//go:build go1.27\n\npackage p\n", false, false},
		{"negated go1.27 on 1.25", "//go:build !go1.27\n\npackage p\n", true, false},
		{"fwexp or go1.27 on 1.27", "//go:build fwexp || go1.27\n\npackage p\n", false, false},
		{"fwexp or go1.27 on 1.25", "//go:build fwexp || go1.27\n\npackage p\n", true, true},
		{"js and wasm", "//go:build js && wasm\n\npackage p\n", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldSkipBuildTagSourceForGo([]byte(tc.src), tc.skipGo127); got != tc.wantSkip {
				t.Fatalf("got %v, want %v for %q", got, tc.wantSkip, tc.src)
			}
		})
	}
}
