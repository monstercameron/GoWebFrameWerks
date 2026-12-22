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
	"slices"
	"sort"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type fakeCol struct{}
func (fakeCol) Put(x int) {}

func badPatterns(ctx context.Context, list *rx.KeyedList[int, int], derived *rx.KeyedList[int, int], taskCol fakeCol, items []int) int {
	// 1. PeekAll()[i]
	v := list.PeekAll()[0]

	// 2. sort.Slice with a plain ordered less func (patched to slices.Sort)
	sort.Slice(items, func(i, j int) bool { return items[i] < items[j] })
	sort.Ints(items)
	_ = slices.Index(items, 0)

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

func TestRunPerfVetRouteSplitRule(t *testing.T) {
	// 1. Router with 8 distinct routes and zero LazyBinary -> FW-VET-ROUTE-SPLIT warning.
	dir := t.TempDir()
	srcNoSplit := `package appui

import "github.com/monstercameron/GoWebFrameWerks/router"

func setupRoutes(mux *router.Mux) {
	mux.Handle("/r1", nil)
	mux.Handle("/r2", nil)
	mux.Page("/r3", nil)
	mux.Page("/r4", nil)
	mux.Page("/r5", nil)
	mux.LoadedPage("/r6", nil)
	mux.LoadedPage("/r7", nil)
	mux.LoadedPage("/r8", nil)
}
`
	if err := os.WriteFile(filepath.Join(dir, "routes.go"), []byte(srcNoSplit), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := RunPerfVet(dir)
	if err != nil {
		t.Fatalf("RunPerfVet() err = %v", err)
	}
	found := false
	for _, d := range res.Diagnostics {
		if d.Code == "FW-VET-ROUTE-SPLIT" {
			found = true
			if d.Severity != "warning" {
				t.Errorf("severity = %q, want warning", d.Severity)
			}
			if !strings.Contains(d.Hint, "router.LazyBinary") || !strings.Contains(d.Hint, "router.PrefetchBinary") {
				t.Errorf("hint missing LazyBinary/PrefetchBinary: %q", d.Hint)
			}
		}
	}
	if !found {
		t.Fatalf("expected FW-VET-ROUTE-SPLIT diagnostic, got %+v", res.Diagnostics)
	}

	// 2. With router.LazyBinary present -> no warning.
	dirSplit := t.TempDir()
	srcWithSplit := `package appui

import "github.com/monstercameron/GoWebFrameWerks/router"

func setupRoutes(mux *router.Mux) {
	mux.Handle("/r1", nil)
	mux.Handle("/r2", nil)
	mux.Page("/r3", nil)
	mux.Page("/r4", nil)
	mux.Page("/r5", nil)
	mux.LoadedPage("/r6", nil)
	mux.LoadedPage("/r7", nil)
	mux.Handle("/admin", router.LazyBinary("/_fw/assets/admin.wasm"))
}
`
	if err := os.WriteFile(filepath.Join(dirSplit, "routes.go"), []byte(srcWithSplit), 0o644); err != nil {
		t.Fatal(err)
	}
	resSplit, err := RunPerfVet(dirSplit)
	if err != nil {
		t.Fatalf("RunPerfVet(split) err = %v", err)
	}
	for _, d := range resSplit.Diagnostics {
		if d.Code == "FW-VET-ROUTE-SPLIT" {
			t.Fatalf("unexpected FW-VET-ROUTE-SPLIT when router.LazyBinary is used: %+v", d)
		}
	}

	// 3. Fewer than 8 distinct routes (duplicates collapse) -> no warning.
	dirSmall := t.TempDir()
	srcSmall := `package appui

import "github.com/monstercameron/GoWebFrameWerks/router"

func setupRoutes(mux *router.Mux) {
	mux.Page("/a", nil)
	mux.Page("/a", nil)
	mux.Page("/b", nil)
	mux.Page("/c", nil)
	mux.Page("/d", nil)
	mux.Page("/e", nil)
	mux.Page("/f", nil)
	mux.Page("/g", nil)
}
`
	if err := os.WriteFile(filepath.Join(dirSmall, "routes.go"), []byte(srcSmall), 0o644); err != nil {
		t.Fatal(err)
	}
	resSmall, err := RunPerfVet(dirSmall)
	if err != nil {
		t.Fatalf("RunPerfVet(small) err = %v", err)
	}
	for _, d := range resSmall.Diagnostics {
		if d.Code == "FW-VET-ROUTE-SPLIT" {
			t.Fatalf("unexpected FW-VET-ROUTE-SPLIT for 7 distinct routes: %+v", d)
		}
	}

	// 4. Standard net/http ServeMux without router import -> no warning.
	dirHTTP := t.TempDir()
	srcHTTP := `package srv

import "net/http"

func setupHTTP(mux *http.ServeMux) {
	mux.Handle("/1", nil)
	mux.Handle("/2", nil)
	mux.Handle("/3", nil)
	mux.Handle("/4", nil)
	mux.Handle("/5", nil)
	mux.Handle("/6", nil)
	mux.Handle("/7", nil)
	mux.Handle("/8", nil)
}
`
	if err := os.WriteFile(filepath.Join(dirHTTP, "http.go"), []byte(srcHTTP), 0o644); err != nil {
		t.Fatal(err)
	}
	resHTTP, err := RunPerfVet(dirHTTP)
	if err != nil {
		t.Fatalf("RunPerfVet(http) err = %v", err)
	}
	for _, d := range resHTTP.Diagnostics {
		if d.Code == "FW-VET-ROUTE-SPLIT" {
			t.Fatalf("unexpected FW-VET-ROUTE-SPLIT for net/http ServeMux: %+v", d)
		}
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
