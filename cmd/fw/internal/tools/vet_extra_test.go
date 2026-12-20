package tools

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

func parseVetSnippet(t *testing.T, relPath, src string) (*token.FileSet, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, relPath, src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse %s: %v", relPath, err)
	}
	return fset, f
}

func TestCheckBlockingInHandlers(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		src := `package ui

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

type holder struct {
	wg sync.WaitGroup
}

func BadComponent(ctx context.Context, db *idb.DB, ch chan int, s *holder) h.Node {
	var localWG sync.WaitGroup
	return h.Div(
		h.Button(h.Click(func() {
			time.Sleep(10 * time.Millisecond)
		})),
		h.Form(h.Submit(func() {
			_ = <-ch
		})),
		h.Button(h.On("click", func(_ h.Event) {
			localWG.Wait()
			s.wg.Wait()
		})),
		h.Input(h.OnKeyDown(func(_ h.Event) {
			_, _ = idb.Open(ctx, "notes", idb.OpenOpts{})
			_, _, _ = idb.Get[string](ctx, db, "notes", "k1")
			_ = idb.Put(ctx, db, "notes", "k1", "v1")
			_ = idb.Delete(ctx, db, "notes", "k1")
			_ = db.ReadTx(ctx, []string{"notes"}, nil)
			_ = db.WriteTx(ctx, []string{"notes"}, nil)
		})),
		h.Input(h.OnChange(func(_ h.Event) {
			_, _ = http.Get("/api/ping")
			_, _ = http.Post("/api/save", "application/json", nil)
		})),
	)
}
`
		fset, f := parseVetSnippet(t, "ui/bad_handlers.go", src)
		diags := checkBlockingInHandlers(fset, f, "ui/bad_handlers.go")
		// Expected 12 findings:
		// 1: time.Sleep
		// 2: <-ch
		// 3: localWG.Wait()
		// 4: s.wg.Wait()
		// 5: idb.Open
		// 6: idb.Get
		// 7: idb.Put
		// 8: idb.Delete
		// 9: db.ReadTx
		// 10: db.WriteTx
		// 11: http.Get
		// 12: http.Post
		if len(diags) != 12 {
			t.Fatalf("got %d FW-VET-BLOCKING-HANDLER diagnostics, want 12: %+v", len(diags), diags)
		}
		for _, d := range diags {
			if d.Code != "FW-VET-BLOCKING-HANDLER" {
				t.Errorf("unexpected code %q, want FW-VET-BLOCKING-HANDLER", d.Code)
			}
			if d.Severity != "error" {
				t.Errorf("unexpected severity %q, want error", d.Severity)
			}
			if d.File != "ui/bad_handlers.go" || d.Line <= 0 {
				t.Errorf("invalid location in diagnostic: %+v", d)
			}
		}
	})

	t.Run("aliased_imports", func(t *testing.T) {
		src := `package ui

import (
	tm "time"

	html "github.com/monstercameron/GoWebFrameWerks/h"
)

func Aliased() html.Node {
	return html.Button(html.Click(func() {
		tm.Sleep(tm.Second)
	}))
}
`
		fset, f := parseVetSnippet(t, "ui/aliased.go", src)
		diags := checkBlockingInHandlers(fset, f, "ui/aliased.go")
		if len(diags) != 1 || diags[0].Code != "FW-VET-BLOCKING-HANDLER" {
			t.Fatalf("got %+v, want 1 FW-VET-BLOCKING-HANDLER diagnostic", diags)
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		src := `package ui

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func GoodComponent(ctx context.Context, db *idb.DB, ch chan int) h.Node {
	count := rx.New(0)
	var wg sync.WaitGroup

	// Outside event handlers, blocking calls are not flagged by this check.
	time.Sleep(time.Millisecond)
	_, _ = idb.Open(ctx, "ok", idb.OpenOpts{})

	return h.Div(
		h.OnMount(func(mCtx context.Context, _ *h.ElRef) {
			app.Go(mCtx, func(c context.Context) {
				_, _ = idb.Open(c, "ok", idb.OpenOpts{})
			})
		}),
		h.Button(h.Click(func() {
			count.Update(func(v int) int { return v + 1 })
			// Wrapped in go func(): allowed.
			go func() {
				time.Sleep(time.Second)
				_ = <-ch
				wg.Wait()
				_, _ = http.Get("/api/ok")
			}()
		})),
		h.Form(h.Submit(func() {
			// Wrapped in app.Go(...): allowed.
			app.Go(ctx, func(c context.Context) {
				_ = idb.Put(c, db, "notes", "k1", "v1")
				_ = idb.Delete(c, db, "notes", "k1")
			})
		})),
		h.Button(h.On("click", func(_ h.Event) {
			// Non-blocking select with default branch: allowed.
			select {
			case <-ch:
			default:
			}
			// wg.Go and time.AfterFunc run callbacks off the event tick: allowed.
			wg.Go(func() {
				time.Sleep(time.Millisecond)
				_ = db.ReadTx(ctx, []string{"notes"}, nil)
			})
			time.AfterFunc(time.Second, func() {
				time.Sleep(time.Millisecond)
				_ = db.WriteTx(ctx, []string{"notes"}, nil)
			})
		})),
	)
}
`
		fset, f := parseVetSnippet(t, "ui/good_handlers.go", src)
		diags := checkBlockingInHandlers(fset, f, "ui/good_handlers.go")
		if len(diags) != 0 {
			t.Fatalf("expected 0 FW-VET-BLOCKING-HANDLER diagnostics, got %d: %+v", len(diags), diags)
		}
	})
}

// TestTakesTrackFirstMatchesRx guards the method set used by checkGetNilMisuse:
// every exported rx function or method whose first parameter is *Track must be
// listed by takesTrackFirst, or a nil track passed to it goes unreported.
func TestTakesTrackFirstMatchesRx(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "..", "rx", "*.go"))
	if err != nil {
		t.Fatalf("glob rx sources: %v", err)
	}
	if len(files) == 0 {
		t.Skip("rx sources not found relative to cmd/fw/internal/tools")
	}
	fset := token.NewFileSet()
	ctxt := build.Default
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		// Files whose build constraints fail here (for example fwexp && go1.27
		// generic methods) are not part of the default build and may not parse.
		if ok, err := ctxt.MatchFile(filepath.Dir(path), filepath.Base(path)); err != nil {
			t.Fatalf("match %s: %v", path, err)
		} else if !ok {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() || fn.Type.Params == nil || len(fn.Type.Params.List) == 0 {
				continue
			}
			star, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
			if !ok {
				continue
			}
			if id, ok := star.X.(*ast.Ident); !ok || id.Name != "Track" {
				continue
			}
			if !takesTrackFirst(fn.Name.Name) {
				t.Errorf("%s: %s takes *Track first but takesTrackFirst does not list it", filepath.Base(path), fn.Name.Name)
			}
		}
	}
}

func TestCheckGetNilMisuse(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		src := `package ui

import "github.com/monstercameron/GoWebFrameWerks/rx"

type state struct {
	name *rx.Signal[string]
}

func BadReads(st *state) string {
	count := rx.New(0)
	_ = count.Get(nil)
	list := rx.NewKeyedList[string, int](nil, func(v int) string { return "" })
	_, _ = list.At(nil, 0)
	_ = list.Len(nil)
	_ = rx.UseResourceTracked(nil, res)
	return st.name.Get(nil)
}
`
		fset, f := parseVetSnippet(t, "ui/bad_get_nil.go", src)
		diags := checkGetNilMisuse(fset, f, "ui/bad_get_nil.go")
		if len(diags) != 5 {
			t.Fatalf("got %d FW-VET-GET-NIL diagnostics, want 5: %+v", len(diags), diags)
		}
		for _, d := range diags {
			if d.Code != "FW-VET-GET-NIL" {
				t.Errorf("unexpected code %q, want FW-VET-GET-NIL", d.Code)
			}
			if d.Severity != "error" {
				t.Errorf("unexpected severity %q, want error", d.Severity)
			}
			if d.File != "ui/bad_get_nil.go" || d.Line <= 0 {
				t.Errorf("invalid location in diagnostic: %+v", d)
			}
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		src := `package ui

import (
	"context"
	"net/http"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func GoodReads(ctx context.Context, db *idb.DB, t *rx.Track, hdr http.Header, pool *sync.Pool) {
	count := rx.New(42)
	_ = count.Peek()
	_ = count.Get(t)
	_ = count.Get(rx.Untracked())
	_ = hdr.Get("Content-Type")
	_ = pool.Get()
	_, _, _ = idb.Get[string](ctx, db, "notes", "k1")
}
`
		fset, f := parseVetSnippet(t, "ui/good_get.go", src)
		diags := checkGetNilMisuse(fset, f, "ui/good_get.go")
		if len(diags) != 0 {
			t.Fatalf("expected 0 FW-VET-GET-NIL diagnostics, got %d: %+v", len(diags), diags)
		}
	})

	t.Run("non_rx_file_ignored", func(t *testing.T) {
		src := `package cache

type Store struct{}

func (s *Store) Get(key any) any { return nil }

func Read(c *Store) any {
	return c.Get(nil)
}
`
		fset, f := parseVetSnippet(t, "cache/store.go", src)
		diags := checkGetNilMisuse(fset, f, "cache/store.go")
		if len(diags) != 1 || diags[0].Severity != "warning" {
			t.Fatalf("got %+v, want one name-match warning", diags)
		}
	})

	t.Run("non_rx_file_name_match_warns", func(t *testing.T) {
		src := `package ui
type view struct{}
func (v *view) At(track any, i int) any { return nil }
func Read(v *view) { _ = v.At(nil, 0) }
`
		fset, f := parseVetSnippet(t, "ui/view.go", src)
		diags := checkGetNilMisuse(fset, f, "ui/view.go")
		if len(diags) != 1 || diags[0].Severity != "warning" {
			t.Fatalf("got %+v, want one name-match warning", diags)
		}
	})

	t.Run("unproven_receiver_is_warning", func(t *testing.T) {
		src := `package ui

import "github.com/monstercameron/GoWebFrameWerks/rx"

type customCache struct{}

func (c *customCache) Get(key any) any { return nil }

func MixedReads(c *customCache) {
	sig := rx.New(1)
	_ = sig.Get(nil)
	_ = c.Get(nil)
}
`
		fset, f := parseVetSnippet(t, "ui/mixed_get_nil.go", src)
		diags := checkGetNilMisuse(fset, f, "ui/mixed_get_nil.go")
		if len(diags) != 2 {
			t.Fatalf("got %d FW-VET-GET-NIL diagnostics, want 2: %+v", len(diags), diags)
		}
		if diags[0].Severity != "error" {
			t.Errorf("proven rx receiver severity = %q, want error", diags[0].Severity)
		}
		if diags[1].Severity != "warning" {
			t.Errorf("unproven receiver severity = %q, want warning", diags[1].Severity)
		}
	})
}
