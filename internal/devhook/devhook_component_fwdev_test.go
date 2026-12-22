//go:build fwdev

package devhook

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func resetComponentsForTest(t *testing.T) {
	t.Helper()
	ResetComponents()
	t.Cleanup(ResetComponents)
}

func TestComponentRegistryTree(t *testing.T) {
	resetComponentsForTest(t)

	RecordComponent(1, 0, ComponentMeta{Name: "ui.Home", Kind: "page", File: "ui/app.go", Line: 10, Route: "/"})
	RecordComponent(2, 1, ComponentMeta{Name: "ui.Row", Kind: "for-row", Key: "42", HasKey: true})
	RecordComponent(3, 1, ComponentMeta{Name: "ui.Row", Kind: "for-row", Key: "7", HasKey: true})
	RecordComponent(0, 0, ComponentMeta{Name: "ignored"})

	got := Components()
	if len(got) != 3 {
		t.Fatalf("len(Components()) = %d, want 3", len(got))
	}
	for i, wantID := range []uint64{1, 2, 3} {
		if got[i].OwnerID != wantID {
			t.Errorf("Components()[%d].OwnerID = %d, want %d (creation order)", i, got[i].OwnerID, wantID)
		}
	}
	if got[0].ChildCount != 2 {
		t.Errorf("home ChildCount = %d, want 2", got[0].ChildCount)
	}
	if got[1].ParentID != 1 || got[1].Key != "42" || !got[1].HasKey {
		t.Errorf("row = %+v, want parent 1, key 42", got[1])
	}
	if got[0].Route != "/" || got[0].File != "ui/app.go" || got[0].Line != 10 {
		t.Errorf("home = %+v, want route / and ui/app.go:10", got[0])
	}
}

func TestRecordComponentAgainKeepsOrderAndRoute(t *testing.T) {
	resetComponentsForTest(t)

	RecordComponent(1, 0, ComponentMeta{Name: "a", Kind: "page", Route: "/x"})
	RecordComponent(2, 0, ComponentMeta{Name: "b", Kind: "if"})
	RecordComponent(1, 0, ComponentMeta{Name: "a2", Kind: "page"})

	got := Components()
	if len(got) != 2 || got[0].OwnerID != 1 {
		t.Fatalf("Components() = %+v, want owner 1 first", got)
	}
	if got[0].Name != "a2" {
		t.Errorf("Name = %q, want a2", got[0].Name)
	}
	if got[0].Route != "/x" {
		t.Errorf("Route = %q, want /x kept when the new meta has none", got[0].Route)
	}
}

func TestRenameComponent(t *testing.T) {
	tests := []struct {
		name     string
		id       uint64
		file     string
		line     int
		want     bool
		wantFile string
		wantLine int
	}{
		{name: "unknown owner", id: 99, want: false},
		{name: "name only keeps the source", id: 1, want: true, wantFile: "old.go", wantLine: 3},
		{name: "name and source", id: 1, file: "new.go", line: 8, want: true, wantFile: "new.go", wantLine: 8},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resetComponentsForTest(t)
			RecordComponent(1, 0, ComponentMeta{Name: "ui.Home.func1", Kind: "if", File: "old.go", Line: 3})
			if got := RenameComponent(tc.id, "Totals", tc.file, tc.line); got != tc.want {
				t.Fatalf("RenameComponent() = %v, want %v", got, tc.want)
			}
			if !tc.want {
				return
			}
			d, ok := ComponentByID(1)
			if !ok {
				t.Fatalf("ComponentByID(1) not found")
			}
			if d.Name != "Totals" || d.File != tc.wantFile || d.Line != tc.wantLine {
				t.Errorf("got %q %s:%d, want Totals %s:%d", d.Name, d.File, d.Line, tc.wantFile, tc.wantLine)
			}
		})
	}
}

func TestForgetOnOwnerDispose(t *testing.T) {
	resetComponentsForTest(t)

	RecordComponent(5, 0, ComponentMeta{Name: "x"})
	if !HasComponent(5) {
		t.Fatalf("HasComponent(5) = false after RecordComponent")
	}
	RecordOwnerDispose(5)
	if HasComponent(5) {
		t.Errorf("HasComponent(5) = true after RecordOwnerDispose, want false")
	}
	if _, ok := ComponentByID(5); ok {
		t.Errorf("ComponentByID(5) found a disposed component")
	}
}

func TestComponentByIDRunsCallbacksOutsideLock(t *testing.T) {
	resetComponentsForTest(t)

	RecordComponent(1, 0, ComponentMeta{
		Name: "c",
		Reads: func() []ComponentRead {
			// Re-entering the registry would deadlock if a lock were held.
			_ = Components()
			return []ComponentRead{{Key: "cart.n", Ref: "signal@0x1", Kind: "signal", Value: 3, HasValue: true}}
		},
		Effects: func() []ComponentEffect {
			_ = HasComponent(1)
			return []ComponentEffect{{Name: "e", Kind: "effect", Runs: 2}}
		},
	})
	RecordComponent(2, 1, ComponentMeta{Name: "child"})

	d, ok := ComponentByID(1)
	if !ok {
		t.Fatalf("ComponentByID(1) not found")
	}
	if len(d.Reads) != 1 || d.Reads[0].Key != "cart.n" || d.Reads[0].Value != 3 {
		t.Errorf("Reads = %+v, want one cart.n=3", d.Reads)
	}
	if len(d.Effects) != 1 || d.Effects[0].Runs != 2 {
		t.Errorf("Effects = %+v, want one effect with 2 runs", d.Effects)
	}
	if d.ChildCount != 1 {
		t.Errorf("ChildCount = %d, want 1", d.ChildCount)
	}
}

func TestComponentRegistryCap(t *testing.T) {
	resetComponentsForTest(t)

	for i := 1; i <= maxTrackedComponents+10; i++ {
		RecordComponent(uint64(i), 0, ComponentMeta{Name: "c" + strconv.Itoa(i)})
	}
	if got := len(Components()); got != maxTrackedComponents {
		t.Fatalf("len(Components()) = %d, want cap %d", got, maxTrackedComponents)
	}
	// An already tracked component can still be updated at the cap.
	RecordComponent(1, 0, ComponentMeta{Name: "renamed"})
	d, _ := ComponentByID(1)
	if d.Name != "renamed" {
		t.Errorf("Name = %q, want renamed", d.Name)
	}
}

func TestComponentRegistryConcurrent(t *testing.T) {
	resetComponentsForTest(t)

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(base uint64) {
			defer wg.Done()
			for i := uint64(1); i <= 200; i++ {
				id := base*1000 + i
				RecordComponent(id, 0, ComponentMeta{Name: "c"})
				_ = Components()
				_, _ = ComponentByID(id)
				RecordOwnerDispose(id)
			}
		}(uint64(g + 1))
	}
	wg.Wait()
	if got := len(Components()); got != 0 {
		t.Errorf("len(Components()) = %d after every owner was disposed, want 0", got)
	}
}

func fnLocationTarget() {}

func TestFuncLocation(t *testing.T) {
	closure := func() {}
	tests := []struct {
		name     string
		fn       any
		wantName string
		wantFile string
		zero     bool
	}{
		{name: "nil", fn: nil, zero: true},
		{name: "not a function value that is nil func", fn: (func())(nil), zero: true},
		{name: "named function", fn: fnLocationTarget, wantName: "devhook.fnLocationTarget", wantFile: "devhook/devhook_component_fwdev_test.go"},
		{name: "closure", fn: closure, wantName: "devhook.TestFuncLocation.func1", wantFile: "devhook/devhook_component_fwdev_test.go"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FuncLocation(tc.fn)
			if tc.zero {
				if got != (FuncLoc{}) {
					t.Fatalf("FuncLocation() = %+v, want zero", got)
				}
				return
			}
			if got.Name != tc.wantName || got.File != tc.wantFile || got.Line <= 0 {
				t.Errorf("FuncLocation() = %+v, want %s in %s with a line", got, tc.wantName, tc.wantFile)
			}
		})
	}
}

func TestCallerLocation(t *testing.T) {
	file, line := CallerLocation(0)
	if file != "devhook/devhook_component_fwdev_test.go" || line <= 0 {
		t.Errorf("CallerLocation(0) = %q:%d, want this test file", file, line)
	}
	if f, l := CallerLocation(-3); f == "" || l <= 0 {
		t.Errorf("CallerLocation(-3) = %q:%d, want a clamped skip to still resolve", f, l)
	}
}

func TestSourcePath(t *testing.T) {
	file, line := CallerLocation(0)
	_, want, _, _ := runtime.Caller(0)
	want = strings.ReplaceAll(want, "\\", "/")
	if !filepath.IsAbs(filepath.FromSlash(want)) {
		want = "" // a -trimpath test binary has no absolute path
	}
	if got := SourcePath(file, line); got != want {
		t.Errorf("SourcePath(%q, %d) = %q, want %q", file, line, got, want)
	}

	recordSource(`C:\work\shop\ui\app.go`, 7)
	if got := SourcePath("ui/app.go", 7); got != "C:/work/shop/ui/app.go" {
		t.Errorf("SourcePath() of a Windows path = %q, want C:/work/shop/ui/app.go", got)
	}
	recordSource("/other/ui/app.go", 7)
	if got := SourcePath("ui/app.go", 7); got != "" {
		t.Errorf("SourcePath() of a location two files share = %q, want none", got)
	}
	recordSource("example.com/shop/ui/page.go", 9)
	if got := SourcePath("ui/page.go", 9); got != "" {
		t.Errorf("SourcePath() of a -trimpath location = %q, want none", got)
	}
	if got := SourcePath("ui/missing.go", 1); got != "" {
		t.Errorf("SourcePath() of an unknown location = %q, want none", got)
	}
}

func TestShortFuncNameAndFile(t *testing.T) {
	if got := shortFuncName("github.com/x/y/app.Foo.func1"); got != "app.Foo.func1" {
		t.Errorf("shortFuncName() = %q, want app.Foo.func1", got)
	}
	if got := shortFuncName("main.main"); got != "main.main" {
		t.Errorf("shortFuncName() = %q, want main.main", got)
	}
	for in, want := range map[string]string{
		`C:\work\proj\ui\app.go`: "ui/app.go",
		"app.go":                 "app.go",
		"/ui/app.go":             "ui/app.go",
	} {
		if got := shortFile(in); got != want {
			t.Errorf("shortFile(%q) = %q, want %q", in, got, want)
		}
	}
}
