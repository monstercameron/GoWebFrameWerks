package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

func TestVetIgnoreDirective(t *testing.T) {
	testCases := []struct {
		name      string
		src       string
		diags     []diag.Diagnostic
		wantCodes []string
	}{
		{
			name:      "reasoned directive suppresses the next line",
			src:       "package sample\n//fw:ignore FW-VET-TEST deliberate example\nvar x = 1\n",
			diags:     []diag.Diagnostic{{Code: "FW-VET-TEST", File: "sample.go", Line: 3}},
			wantCodes: nil,
		},
		{
			name:      "directive without reason does not suppress and is reported",
			src:       "package sample\n//fw:ignore FW-VET-TEST\nvar x = 1\n",
			diags:     []diag.Diagnostic{{Code: "FW-VET-TEST", File: "sample.go", Line: 3}},
			wantCodes: []string{"FW-VET-TEST", "FW-VET-IGNORE"},
		},
		{
			name:      "directive for another rule does not suppress",
			src:       "package sample\n//fw:ignore FW-VET-OTHER stale reason\nvar x = 1\n",
			diags:     []diag.Diagnostic{{Code: "FW-VET-TEST", File: "sample.go", Line: 3}},
			wantCodes: []string{"FW-VET-TEST", "FW-VET-IGNORE"},
		},
		{
			name:      "directive with no finding is reported as stale",
			src:       "package sample\n//fw:ignore FW-VET-OTHER stale reason\nvar y = 2\n",
			diags:     nil,
			wantCodes: []string{"FW-VET-IGNORE"},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "sample.go"), []byte(tc.src), 0o644); err != nil {
				t.Fatal(err)
			}
			got := applyVetIgnores(dir, tc.diags)
			var codes []string
			for _, d := range got {
				codes = append(codes, d.Code)
			}
			if strings.Join(codes, ",") != strings.Join(tc.wantCodes, ",") {
				t.Fatalf("got %v, want %v", codes, tc.wantCodes)
			}
		})
	}
}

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

func TestScansSkipNestedCheckouts(t *testing.T) {
	root := t.TempDir()
	writeTempGoFile(t, root, "main.go", "package sample\n// TODO(#98): selected diagnostic\nfunc main() {}\n")
	writeTempGoFile(t, root, "ordinary/sub.go", "package ordinary\nfunc f() {}\n")
	writeTempGoFile(t, root, "module/go.mod", "module example.com/nested\n")
	writeTempGoFile(t, root, "module/lib.go", "package module\nfunc f() {}\n")
	writeTempGoFile(t, root, "README.md", "# selected\n")
	writeTempGoFile(t, root, "worktree/README.md", "# nested\n")
	writeTempGoFile(t, root, "worktree/.git", "gitdir: ../.git/worktrees/nested\n")
	writeTempGoFile(t, root, "worktree/bad.go", "package bad\n// TODO(#98): nested diagnostic\nfunc f() {}\n")
	if err := os.MkdirAll(filepath.Join(root, "repo", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTempGoFile(t, root, "repo/bad.go", "package bad\n// TODO(#98): nested repo\nfunc f() {}\n")
	base, err := RunVet(root)
	if err != nil {
		t.Fatal(err)
	}
	if base.FilesScanned != 3 {
		t.Fatalf("got %v scanned files, want 3", base.FilesScanned)
	}
	docs, err := RunDocLint(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if docs.FilesChecked != 1 {
		t.Fatalf("got %v docs, want 1", docs.FilesChecked)
	}
	// Selecting a checkout as the root remains intentional and scans its files.
	selected, err := RunVet(filepath.Join(root, "worktree"))
	if err != nil {
		t.Fatal(err)
	}
	if selected.FilesScanned != 1 {
		t.Fatalf("got %v files, want 1", selected.FilesScanned)
	}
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
		if d.Code == "FW-VET-PARALLEL-CLOSURE" || d.Code == "FW-VET-INIT-DOM" || d.Code == "FW-VET-EFFECT-SSR" || d.Code == "FW-VET-TW-CLASS" || d.Severity == "error" {
			t.Errorf("unexpected vet diagnostic on repo: %+v", d)
		}
	}
}

func TestVetTWClassLiterals(t *testing.T) {
	t.Run("valid_classes_and_arbitrary_values", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/good_tw.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	twalias "github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func GoodCard(active *rx.Signal[bool], dyn string) h.Node {
	return h.Div(
		tw.Class("flex items-center justify-between gap-4 p-4 bg-blue-600/80 text-white rounded-lg dark:md:hover:bg-blue-700"),
		tw.Class("bg-[#008080] bg-[linear-gradient(90deg,_#000080,_#1084d0)] text-[14px] text-[#ffffff] border-[2px] border-[#000080]"),
		tw.Class("p-[10px] px-[12px] py-[6px] m-[4px] -mt-[2px] w-[230px] max-w-[960px] min-h-[200px] inset-[4px] top-[8px]"),
		tw.Class("rounded-[3px] leading-[1.4] z-[999] opacity-[0.42] shadow-[inset_-1px_-1px_#0a0a0a] font-[550] font-['MS_Sans_Serif',sans-serif]"),
		tw.Class("md:grid-cols-[230px_minmax(0,1fr)] grid-rows-[auto_1fr_auto] hover:bg-[var(--win_bg,_#000080)] font-['My\\_Font']"),
		tw.Class("flex " + "items-center " + "p-2"),
		twalias.ClassWhen(active.Get, "bg-emerald-600 hover:bg-[#047857] disabled:opacity-[0.5]"),
		// Non-literal dynamic string is ignored by static vet.
		tw.Class(dyn),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-TW-CLASS"); got != 0 {
			t.Fatalf("expected 0 FW-VET-TW-CLASS diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})

	t.Run("unknown_tokens_bad_variants_injections_and_suggestions", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_tw.go", `package ui

import (
	twx "github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func BadCard(active *rx.Signal[bool]) h.Node {
	return h.Div(
		twx.Class("flxe grid-col-3 bg-blu-600 hover:itms-center"),
		twx.Class("hovr:bg-blue-600 bogus:flex"),
		twx.Class("bg-red-500;color:green p-4{display:none} bg-[url(javascript:alert(1))]"),
		twx.ClassWhen(active.Get, "hover:bg-[expression(alert(1))] bg-[</style><script>] font-['unclosed]"),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		var twDiags []string
		byToken := make(map[string]struct {
			severity string
			line     int
			col      int
			msg      string
			hint     string
		})
		for _, d := range res.Diagnostics {
			if d.Code != "FW-VET-TW-CLASS" {
				continue
			}
			twDiags = append(twDiags, d.Message+" | "+d.Hint)
			if d.Severity != "error" {
				t.Errorf("expected error severity for FW-VET-TW-CLASS, got %q (%+v)", d.Severity, d)
			}
			if d.Line <= 0 || d.Col <= 0 {
				t.Errorf("expected valid line:col, got %d:%d (%+v)", d.Line, d.Col, d)
			}
			for _, tok := range []string{
				"flxe", "grid-col-3", "bg-blu-600", "hover:itms-center",
				"hovr:bg-blue-600", "bogus:flex",
				"bg-red-500;color:green", "p-4{display:none}", "bg-[url(javascript:alert(1))]",
				"hover:bg-[expression(alert(1))]", "bg-[</style><script>]", "font-['unclosed]",
			} {
				if strings.Contains(d.Message, `"`+tok+`"`) {
					byToken[tok] = struct {
						severity string
						line     int
						col      int
						msg      string
						hint     string
					}{d.Severity, d.Line, d.Col, d.Message, d.Hint}
				}
			}
		}
		if len(twDiags) != 12 {
			t.Fatalf("expected 12 FW-VET-TW-CLASS diagnostics, got %d:\n%s", len(twDiags), strings.Join(twDiags, "\n"))
		}

		// Verify "Did you mean" edit-distance suggestions on typos.
		wantHints := map[string]string{
			"flxe":              `Did you mean "flex"?`,
			"grid-col-3":        `Did you mean "grid-cols-3"?`,
			"bg-blu-600":        `Did you mean "bg-blue-600"?`,
			"hover:itms-center": `Did you mean "hover:items-center"?`,
			"hovr:bg-blue-600":  `Did you mean "hover"?`,
		}
		for tok, wantSub := range wantHints {
			got, ok := byToken[tok]
			if !ok {
				t.Errorf("missing diagnostic for token %q", tok)
				continue
			}
			if !strings.Contains(got.hint, wantSub) {
				t.Errorf("token %q hint = %q, want substring %q", tok, got.hint, wantSub)
			}
		}

		// Verify injection tokens were reported.
		for _, injTok := range []string{
			"bg-red-500;color:green",
			"p-4{display:none}",
			"bg-[url(javascript:alert(1))]",
			"hover:bg-[expression(alert(1))]",
			"bg-[</style><script>]",
			"font-['unclosed]",
		} {
			if _, ok := byToken[injTok]; !ok {
				t.Errorf("expected FW-VET-TW-CLASS diagnostic for injection token %q", injTok)
			}
		}
	})

	t.Run("css_value_breakout_rejections", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/breakout_tw.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func Breakout() h.Node {
	return h.Div(
		tw.Class("bg-[red/*]"),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-TW-CLASS"); got != 1 {
			t.Fatalf("expected 1 FW-VET-TW-CLASS diagnostic for bg-[red/*], got %d: %+v", got, res.Diagnostics)
		}

		for _, bad := range []string{
			"red/*",
			`"red/*"`,
			"linear-gradient(red,blue",
			"x[",
			"(",
			")",
			"]",
			"([)]",
			"\"a\nb\"",
			"'a\rb'",
			"\"a\fb\"",
		} {
			if msg := vetValidateCSSValue(bad); msg == "" {
				t.Errorf("vetValidateCSSValue(%q) = empty, want rejection", bad)
			}
		}
	})
}

func TestVetWebBlockingInHandlers(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/web_blocking.go", `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/parallel"
	"github.com/monstercameron/GoWebFrameWerks/web/cache"
	"github.com/monstercameron/GoWebFrameWerks/web/crypto"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
	"github.com/monstercameron/GoWebFrameWerks/web/interop"
	"github.com/monstercameron/GoWebFrameWerks/web/locks"
	"github.com/monstercameron/GoWebFrameWerks/web/media"
	"github.com/monstercameron/GoWebFrameWerks/web/push"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
	"github.com/monstercameron/GoWebFrameWerks/web/scheduler"
	"github.com/monstercameron/GoWebFrameWerks/web/storage"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func BadWebHandlers(ctx context.Context, rec *media.Recorder, c *cache.Cache, db *idb.DB) h.Node {
	return h.Div(
		h.Button(h.Click(func() {
			_ = device.ShowNotification(ctx, "Hi", "Body")
			_, _ = push.Subscribe(ctx, "vapid")
			_, _ = media.UserMedia(ctx, media.MediaConstraints{})
			_ = locks.Lock(ctx, "k", nil)
			_ = scheduler.Yield(ctx)
			_, _ = pwa.Register(ctx, "/sw.js")
		})),
		h.Button(h.OnClick(func(_ h.Event) {
			_, _ = rec.StopAndCollect(ctx)
			_, _, _ = crypto.EncryptAESGCM(ctx, nil, nil, nil)
			_, _ = cache.Open(ctx, "v1")
			_, _, _ = c.Match(ctx, "/api")
		})),
		h.Button(h.DblClick(func() {
			_, _ = storage.Estimate(ctx)
			_, _ = idb.All[string](ctx, db, "items")
		})),
		h.Button(h.RightClick(func() {
			_ = interop.LoadScript(ctx, interop.ScriptPolicy{Src: "/app.js"})
		})),
		h.Div(h.OnDocument("keydown", func(_ h.Event) {
			_, _ = parallel.Map[int, int](ctx, nil, nil)
		})),
		h.Div(h.OnWindow("focus", func(_ h.Event) {
			_ = device.SetAppBadge(ctx, 1)
		})),
		h.Div(h.Shortcut("ctrl+s", func(_ h.Event) {
			_ = idb.Put(ctx, db, "items", "k", "v")
		})),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-BLOCKING-HANDLER"); got != 16 {
			t.Fatalf("got %d FW-VET-BLOCKING-HANDLER diagnostics, want 16: %+v", got, res.Diagnostics)
		}
	})

	t.Run("wrapped_in_app_go_and_goroutine_passes", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/web_blocking_clean.go", `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
	"github.com/monstercameron/GoWebFrameWerks/web/locks"
	"github.com/monstercameron/GoWebFrameWerks/web/media"
	"github.com/monstercameron/GoWebFrameWerks/web/push"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
	"github.com/monstercameron/GoWebFrameWerks/web/scheduler"
)

func GoodWebHandlers(ctx context.Context, rec *media.Recorder) h.Node {
	return h.Div(
		h.Button(h.Click(func() {
			app.Go(ctx, func(c context.Context) {
				_ = device.ShowNotification(c, "Hi", "Body")
				_, _ = push.Subscribe(c, "vapid")
				_, _ = media.UserMedia(c, media.MediaConstraints{})
				_ = locks.Lock(c, "k", nil)
				_ = scheduler.Yield(c)
				_, _ = pwa.Register(c, "/sw.js")
			})
		})),
		h.Button(h.OnClick(func(_ h.Event) {
			go func() {
				_, _ = rec.StopAndCollect(ctx)
				_ = device.SetAppBadge(ctx, 1)
			}()
		})),
		h.Button(h.DblClick(func() {
			app.Go(ctx, func(c context.Context) {
				_ = scheduler.Yield(c)
			})
		})),
		h.Div(h.Shortcut("ctrl+k", func(_ h.Event) {
			app.Go(ctx, func(c context.Context) {
				_ = device.ShowNotification(c, "Shortcut", "OK")
			})
		})),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-BLOCKING-HANDLER"); got != 0 {
			t.Fatalf("expected 0 FW-VET-BLOCKING-HANDLER diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetTWTransformUtilitiesAndRunTWVet(t *testing.T) {
	t.Run("accepts_all_transform_origin_order_and_negative_utilities", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/modal.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func Modal(open *rx.Signal[bool]) h.Node {
	return h.Div(
		tw.Class("fixed top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2"),
		tw.Class("translate-x-4 translate-y-[12px] -translate-x-[2rem] translate-x-full -translate-y-full translate-x-0.5 translate-y-px"),
		tw.Class("rotate-0 rotate-45 -rotate-90 rotate-12.5 -rotate-[0.5turn]"),
		tw.Class("scale-0 scale-95 scale-100 scale-x-50 -scale-y-100 -scale-[1.25]"),
		tw.Class("skew-x-6 -skew-y-3 skew-x-[15deg] -skew-y-[0.2rad]"),
		tw.Class("origin-center origin-top origin-top-right origin-right origin-bottom-right origin-bottom origin-bottom-left origin-left origin-top-left origin-[33%_75%]"),
		tw.Class("order-first order-last order-none order-1 order-12 -order-2 order-[99] -order-[5]"),
		tw.Class("transform transform-none transform-gpu"),
		tw.ClassWhen(open.Get, "md:hover:-translate-x-1/2 dark:focus-visible:scale-105 sm:-rotate-45"),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-TW-CLASS"); got != 0 {
			t.Fatalf("expected 0 FW-VET-TW-CLASS diagnostics, got %d: %+v", got, res.Diagnostics)
		}

		twRes, err := RunTWVet(dir)
		if err != nil {
			t.Fatalf("RunTWVet() err = %v", err)
		}
		if twRes.FilesScanned != 1 {
			t.Fatalf("RunTWVet FilesScanned = %d, want 1", twRes.FilesScanned)
		}
		if len(twRes.Diagnostics) != 0 {
			t.Fatalf("RunTWVet expected 0 diagnostics, got %+v", twRes.Diagnostics)
		}
	})

	t.Run("rejects_invalid_and_unsafe_transform_tokens", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_transform.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func BadTransform() h.Node {
	return h.Div(
		tw.Class("translate-x-auto translate-4 translate-x-[url(javascript:alert(1))] -translate-x-[expression(alert(1))]"),
		tw.Class("rotate-abc rotate-[10deg;color:red] scale-z-50 scale-[url(x)]"),
		tw.Class("skew-6 skew-x-[</style><script>] origin-diagonal order-0 -order-first -order-last -order-none"),
		tw.Class("tranlsate-x-4 -rotat-45"),
	)
}
`)
		res, err := RunTWVet(dir)
		if err != nil {
			t.Fatalf("RunTWVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-TW-CLASS"); got != 17 {
			t.Fatalf("expected 17 FW-VET-TW-CLASS diagnostics, got %d: %+v", got, res.Diagnostics)
		}
		var sawTranslateHint, sawRotateHint bool
		for _, d := range res.Diagnostics {
			if strings.Contains(d.Message, `"tranlsate-x-4"`) && strings.Contains(d.Hint, `Did you mean "translate-x-4"?`) {
				sawTranslateHint = true
			}
			if strings.Contains(d.Message, `"-rotat-45"`) && strings.Contains(d.Hint, `Did you mean "-rotate-45"?`) {
				sawRotateHint = true
			}
		}
		if !sawTranslateHint || !sawRotateHint {
			t.Fatalf("expected typo suggestions for translate/rotate (translate=%v, rotate=%v): %+v", sawTranslateHint, sawRotateHint, res.Diagnostics)
		}
	})

	t.Run("RunTWVet_skips_test_and_ignored_dirs_and_only_runs_tw_check", func(t *testing.T) {
		dir := t.TempDir()
		// Package-level rx.New should NOT trigger FW-VET-GLOBAL-SIGNAL in RunTWVet, only FW-VET-TW-CLASS.
		writeTempGoFile(t, dir, "ui/app.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

var globalSig = rx.New(1)

func App() h.Node {
	_ = globalSig
	return h.Div(tw.Class("flex bogus-tw-class"))
}
`)
		// Should be skipped because it is a _test.go file.
		writeTempGoFile(t, dir, "ui/app_test.go", `package ui

import "github.com/monstercameron/GoWebFrameWerks/css/tw"

func testHelper() { _ = tw.Class("totally-ignored-in-tests") }
`)
		// Should be skipped because it lives under .fw/.
		writeTempGoFile(t, dir, ".fw/generated.go", `package fwgen

import "github.com/monstercameron/GoWebFrameWerks/css/tw"

func gen() { _ = tw.Class("totally-ignored-in-fw-dir") }
`)

		res, err := RunTWVet(dir)
		if err != nil {
			t.Fatalf("RunTWVet() err = %v", err)
		}
		if res.FilesScanned != 1 {
			t.Fatalf("RunTWVet FilesScanned = %d, want 1", res.FilesScanned)
		}
		if len(res.Diagnostics) != 1 || res.Diagnostics[0].Code != "FW-VET-TW-CLASS" {
			t.Fatalf("RunTWVet diagnostics = %+v, want exactly 1 FW-VET-TW-CLASS", res.Diagnostics)
		}
	})
}

func TestVetExpandedWebBlockingPLT18(t *testing.T) {
	t.Run("flags_new_device_pwa_media_idb_calls", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/plt18_bad.go", `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
	"github.com/monstercameron/GoWebFrameWerks/web/media"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func BadPLT18(ctx context.Context, db *idb.DB) h.Node {
	return h.Div(
		h.Button(h.OnClick(func(_ h.Event) {
			_, _ = device.ReadText(ctx)
			_ = device.WriteText(ctx, "hi")
			_ = device.RequestPointerLock(ctx)
			_ = device.ExitPointerLock(ctx)
			_ = pwa.Update(ctx)
			_ = pwa.Unregister(ctx)
			_, _ = media.GetDisplayMedia(ctx)
		})),
		h.Button(h.OnKeyDown(func(_ h.Event) {
			_ = idb.PutMany(ctx, db, "items", nil)
			_ = idb.DeleteMany(ctx, db, "items", nil)
			_ = idb.Replace(ctx, db, "items", nil)
		})),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-BLOCKING-HANDLER"); got != 10 {
			t.Fatalf("got %d FW-VET-BLOCKING-HANDLER diagnostics, want 10: %+v", got, res.Diagnostics)
		}
	})

	t.Run("clean_when_wrapped_in_app_go", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/plt18_clean.go", `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
	"github.com/monstercameron/GoWebFrameWerks/web/media"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func CleanPLT18(ctx context.Context, db *idb.DB) h.Node {
	return h.Button(h.Click(func() {
		app.Go(ctx, func(c context.Context) {
			_, _ = device.ReadText(c)
			_ = device.WriteText(c, "ok")
			_ = device.RequestPointerLock(c)
			_ = device.ExitPointerLock(c)
			_ = pwa.Update(c)
			_ = pwa.Unregister(c)
			_, _ = media.GetDisplayMedia(c)
			_ = idb.PutMany(c, db, "items", nil)
			_ = idb.DeleteMany(c, db, "items", nil)
			_ = idb.Replace(c, db, "items", nil)
		})
	}))
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-BLOCKING-HANDLER"); got != 0 {
			t.Fatalf("expected 0 FW-VET-BLOCKING-HANDLER diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

// ApplyUpdate waits until the new service worker controls the page (issue #249),
// so a handler must not call it directly.
func TestVetBlockingApplyUpdate(t *testing.T) {
	const page = `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/web/pwa"
)

func Page(ctx context.Context, reg *pwa.Registration) h.Node {
	return h.Div(
		h.Button(h.Click(func() { _ = reg.ApplyUpdate(ctx) })),
		h.Button(h.Click(func() {
			app.Go(ctx, func(c context.Context) { _ = reg.ApplyUpdate(c) })
		})),
	)
}
`
	dir := t.TempDir()
	writeTempGoFile(t, dir, "ui/page.go", page)
	res, err := RunVet(dir)
	if err != nil {
		t.Fatalf("RunVet() err = %v", err)
	}
	if got := countCode(res, "FW-VET-BLOCKING-HANDLER"); got != 1 {
		t.Fatalf("got %d FW-VET-BLOCKING-HANDLER diagnostics, want 1 for the direct call: %+v", got, res.Diagnostics)
	}
}

func TestVetAuthLegacyLockoutSEC13(t *testing.T) {
	dir := t.TempDir()
	writeTempGoFile(t, dir, "server/auth_check.go", `package server

import (
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/auth"
)

func HandleLogin(w http.ResponseWriter, r *http.Request, lock *auth.AccountLockout, user string) {
	_, _ = lock.Check(user)
	_, _ = lock.RecordFailure(user)
	// IP-aware calls must not warn.
	_, _ = lock.CheckIP(user, r.RemoteAddr)
	_, _ = lock.RecordFailureIP(user, r.RemoteAddr)
	_, _ = lock.CheckRequest(r, user)
	_, _ = lock.RecordFailureRequest(r, user)
}
`)
	res, err := RunVet(dir)
	if err != nil {
		t.Fatalf("RunVet() err = %v", err)
	}
	var got []string
	for _, d := range res.Diagnostics {
		if d.Code == "FW-VET-AUTH-LEGACY-LOCKOUT" {
			if d.Severity != "warning" {
				t.Errorf("expected warning severity, got %q", d.Severity)
			}
			got = append(got, d.Message+" | "+d.Hint)
		}
	}
	if len(got) != 2 {
		t.Fatalf("got %d FW-VET-AUTH-LEGACY-LOCKOUT diagnostics, want 2: %+v", len(got), res.Diagnostics)
	}
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "CheckWithIP") || !strings.Contains(joined, "RecordFailureWithIP") {
		t.Fatalf("expected hints referencing CheckWithIP and RecordFailureWithIP, got:\n%s", joined)
	}
}

func TestVetIDBDestructiveMigrationDATA8(t *testing.T) {
	dir := t.TempDir()
	writeTempGoFile(t, dir, "client/migrate.go", `package client

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/web/storage/idb"
)

func OpenDB(ctx context.Context) (*idb.DB, error) {
	return idb.Open(ctx, "appdb", 2, func(u *idb.Upgrader) error {
		if err := u.CreateStore("v2_items", "id"); err != nil {
			return err
		}
		if err := u.DeleteStore("legacy_items"); err != nil {
			return err
		}
		return u.DeleteIndex("v2_items", "old_idx")
	})
}
`)
	res, err := RunVet(dir)
	if err != nil {
		t.Fatalf("RunVet() err = %v", err)
	}
	var got int
	for _, d := range res.Diagnostics {
		if d.Code == "FW-VET-IDB-DESTRUCTIVE-MIGRATION" {
			got++
			if d.Severity != "warning" {
				t.Errorf("expected warning severity, got %q", d.Severity)
			}
			if !strings.Contains(strings.ToLower(d.Hint), "additive") || !strings.Contains(strings.ToLower(d.Hint), "rollback") {
				t.Errorf("expected rollback/additive guidance in hint, got %q", d.Hint)
			}
		}
	}
	if got != 2 {
		t.Fatalf("got %d FW-VET-IDB-DESTRUCTIVE-MIGRATION diagnostics, want 2: %+v", got, res.Diagnostics)
	}
}

func TestVetTableTbody(t *testing.T) {
	t.Run("flags_direct_tr_and_for_returning_tr", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_table.go", `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func BadDirectTr() h.Node {
	return h.Table(h.Tr(h.Td(h.T("x"))))
}

func BadForDirectTr(list *rx.KeyedList[string, string]) h.Node {
	return h.Table(
		h.Thead(h.Tr(h.Th(h.T("H")))),
		h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Tr(h.Td(h.T(item.Peek())))
		}),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-TABLE-TBODY"); got != 2 {
			t.Fatalf("got %d FW-VET-TABLE-TBODY diagnostics, want 2: %+v", got, res.Diagnostics)
		}
	})

	t.Run("clean_with_tbody_slice_spread_or_helpers", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/good_table.go", `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func renderHead() h.Node { return h.Thead(h.Tr(h.Th(h.T("H")))) }
func renderBody() h.Node { return h.Tbody(h.Tr(h.Td(h.T("x")))) }

func GoodTables(items []h.Item, list *rx.KeyedList[string, string]) h.Node {
	return h.Div(
		h.Table(h.Tbody(h.Tr(h.Td(h.T("x"))))),
		h.Table(items...),
		h.Table(renderHead(), renderBody()),
		h.Table(h.For(list, func(_ context.Context, item rx.Read[string], _ rx.Read[int]) h.Node {
			return h.Tbody(h.Tr(h.Td(h.T(item.Peek()))))
		})),
		h.Table(h.Id("empty-table")),
		h.Table(),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-TABLE-TBODY"); got != 0 {
			t.Fatalf("expected 0 FW-VET-TABLE-TBODY diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetRawCSSFlagsRawDeclNotDecls(t *testing.T) {
	dir := t.TempDir()
	writeTempGoFile(t, dir, "ui/styles.go", `package ui

import "github.com/monstercameron/GoWebFrameWerks/css"

var checked = css.Style(css.Decls("display: grid; gap: var(--s3)"))

var raw = css.Style(css.RawDecl("display", "grid"))
`)
	res, err := RunVet(dir)
	if err != nil {
		t.Fatalf("RunVet() err = %v", err)
	}
	if got := countCode(res, "FW-VET-RAW-CSS"); got != 1 {
		t.Fatalf("FW-VET-RAW-CSS count got %d, want 1 (css.RawDecl only): %+v", got, res.Diagnostics)
	}
	for _, d := range res.Diagnostics {
		if d.Code == "FW-VET-RAW-CSS" && d.Line != 7 {
			t.Fatalf("RAW-CSS flagged line %d, want 7 (the RawDecl)", d.Line)
		}
	}
}
