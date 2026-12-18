package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTempGoFile(t *testing.T, dir, rel, src string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func countCode(res VetResult, code string) int {
	n := 0
	for _, d := range res.Diagnostics {
		if d.Code == code {
			n++
		}
	}
	return n
}

func TestVetParallelClosure(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "worker/bad.go", `package worker

import (
	"context"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
)

type Svc struct {
	mult int
}

func (s *Svc) Register(reg *parallel.Registry) {
	factor := 3
	prefix := "row"

	_ = parallel.Define(reg, "bad.closure", func(_ context.Context, x int) (int, error) {
		return x * factor, nil
	})

	_ = parallel.Define[int, int](reg, "bad.generic", func(_ context.Context, x int) (int, error) {
		helper := func() int { return s.mult }
		return x + helper(), nil
	})

	_ = parallel.DefineStream[int, string](reg, "bad.stream", func(_ context.Context, n int, emit func(string) error) error {
		return emit(prefix)
	})
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-PARALLEL-CLOSURE"); got != 3 {
			t.Fatalf("got %d FW-VET-PARALLEL-CLOSURE diagnostics, want 3: %+v", got, res.Diagnostics)
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "worker/good.go", `package worker

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/parallel"
)

const pkgFactor = 7

type outBox struct {
	Sum int
}

var pkgTask = parallel.Define[int, outBox](parallel.NewRegistry(), "good.pkg", func(_ context.Context, x int) (outBox, error) {
	v := x * pkgFactor
	return outBox{Sum: v}, nil
})

func RegisterClean(reg *parallel.Registry) {
	Sum := 999
	factor := 12
	_ = Sum
	_ = factor

	// Shadows enclosing factor as parameter and uses struct field name Sum.
	_ = parallel.Define(reg, "good.shadow_param", func(_ context.Context, factor int) (outBox, error) {
		local := strconv.Itoa(factor)
		_ = local
		return outBox{Sum: factor}, nil
	})

	// Shadows enclosing factor inside body and uses only own locals + package const.
	_ = parallel.DefineStream[int, int](reg, "good.shadow_local", func(_ context.Context, in int, emit func(int) error) error {
		factor := in + pkgFactor
		return emit(factor)
	})

	// Package-level function reference is not a closure literal.
	_ = parallel.Define(reg, "good.named_fn", namedWorker)
}

func namedWorker(_ context.Context, x int) (int, error) {
	return x + pkgFactor, nil
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-PARALLEL-CLOSURE"); got != 0 {
			t.Fatalf("expected 0 FW-VET-PARALLEL-CLOSURE diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetInitDOM(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_init_wasm.go", `//go:build js && wasm

package ui

import wasm "syscall/js"

func init() {
	_ = wasm.Global().Get("window")
	g := wasm.Global()
	_ = g.Get("document").Call("getElementById", "app")
	touchStorage()
}

func touchStorage() {
	_ = wasm.Global().Get("localStorage")
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-INIT-DOM"); got != 3 {
			t.Fatalf("got %d FW-VET-INIT-DOM diagnostics, want 3: %+v", got, res.Diagnostics)
		}
		for _, d := range res.Diagnostics {
			if d.Code == "FW-VET-INIT-DOM" && d.Severity != "warning" {
				t.Fatalf("expected warning severity for FW-VET-INIT-DOM, got %q", d.Severity)
			}
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/good_init_wasm.go", `//go:build js && wasm

package ui

import "syscall/js"

var installHook func()

func init() {
	// Assigning a platform hook without touching window/document is worker-safe.
	installHook = mountDOM
	_ = js.Global().Get("self")
}

func mountDOM() {
	// Non-init DOM access is safe when invoked only on the main UI thread.
	_ = js.Global().Get("window")
	_ = js.Global().Get("document")
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-INIT-DOM"); got != 0 {
			t.Fatalf("expected 0 FW-VET-INIT-DOM diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetEffectSSR(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_effect.go", `package ui

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func CounterPage(ctx context.Context) h.Node {
	count := rx.New(1)
	doubled := rx.New(0)
	rx.Effect(ctx, func(_ context.Context, t *rx.Track) {
		doubled.Set(count.Get(t) * 2)
	})
	return h.Div(h.T(strconv.Itoa(doubled.Peek())))
}

var inlineRoute = func(ctx context.Context) view.Node {
	label := rx.New[string]("init")
	rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
		label.Update(func(prev string) string { return prev + "!" })
	})
	return h.Div(h.T(label.Peek()))
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-EFFECT-SSR"); got != 2 {
			t.Fatalf("got %d FW-VET-EFFECT-SSR diagnostics, want 2: %+v", got, res.Diagnostics)
		}
		for _, d := range res.Diagnostics {
			if d.Code == "FW-VET-EFFECT-SSR" && d.Severity != "warning" {
				t.Fatalf("expected warning severity for FW-VET-EFFECT-SSR, got %q", d.Severity)
			}
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/good_effect.go", `package ui

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func AsyncAndWatchPage(ctx context.Context) h.Node {
	query := rx.New("go")
	results := rx.New("")
	streamErr := rx.New("")

	// Synchronous derived state should use rx.WatchSync or rx.NewMemo (clean).
	rx.WatchSync(ctx, func(t *rx.Track) {
		results.Set("q=" + query.Get(t))
	})

	// Async work via app.Go inside rx.Effect is valid post-mount side effect.
	rx.Effect(ctx, func(effCtx context.Context, t *rx.Track) {
		q := query.Get(t)
		app.Go(effCtx, func(bg context.Context) {
			results.Set(q)
		})
	})

	// Worker subscription + cleanup inside rx.Effect is valid.
	rx.Effect(ctx, func(effCtx context.Context, _ *rx.Track) {
		stop := parallel.SyncList(effCtx, nil, 0, nil, func(err error) {
			if err != nil {
				streamErr.Set(err.Error())
			}
		})
		rx.OnCleanup(effCtx, stop)
	})

	// Timer inside rx.Effect is a valid client side effect.
	rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
		tm := time.AfterFunc(time.Second, func() {
			results.Set("tick")
		})
		_ = tm
	})

	// Effect inside OnMount runs exclusively post-mount.
	return h.Div(
		h.OnMount(func(mountCtx context.Context, _ *h.ElRef) {
			rx.Effect(mountCtx, func(_ context.Context, t *rx.Track) {
				results.Set(query.Get(t))
			})
		}),
	)
}

// Non-component helper function does not return h.Node / view.Node.
func setupNonComponent(ctx context.Context) {
	sig := rx.New(0)
	rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
		sig.Set(1)
	})
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-EFFECT-SSR"); got != 0 {
			t.Fatalf("expected 0 FW-VET-EFFECT-SSR diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetExistingRepoClean(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Clean(filepath.Join(wd, "..", "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		t.Skipf("repo root not found at %s: %v", repoRoot, err)
	}

	res, err := RunVet(repoRoot)
	if err != nil {
		t.Fatalf("RunVet(repoRoot) err = %v", err)
	}
	if res.FilesScanned == 0 {
		t.Fatal("expected FilesScanned > 0")
	}
	for _, d := range res.Diagnostics {
		if d.Code == "FW-VET-PARALLEL-CLOSURE" || d.Code == "FW-VET-INIT-DOM" || d.Code == "FW-VET-EFFECT-SSR" || d.Severity == "error" {
			t.Errorf("unexpected vet diagnostic on repo: %+v", d)
		}
	}
}
