package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/diag"
)

func TestVetA11YClickDiv(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_click.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func BadClickable() h.Node {
	return h.Div(
		h.Div(
			tw.Class("cursor-pointer p-2"),
			h.Click(func() {}),
			h.T("Click me"),
		),
		h.Span(
			h.OnClick(func() {}),
			h.T("Also clickable"),
		),
		h.Div(
			h.On("click", func(_ h.Event) {}),
			h.T("Raw click handler"),
		),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-CLICK-DIV"); got != 3 {
			t.Fatalf("got %d FW-VET-A11Y-CLICK-DIV diagnostics, want 3: %+v", got, res.Diagnostics)
		}
		for _, d := range res.Diagnostics {
			if d.Code != "FW-VET-A11Y-CLICK-DIV" {
				continue
			}
			if d.Severity != "warning" {
				t.Errorf("expected warning severity, got %q", d.Severity)
			}
			if !strings.Contains(d.Hint, "h.Button") || !strings.Contains(d.Hint, `h.Role("button")`) || !strings.Contains(d.Hint, "h.TabIndex(0)") {
				t.Errorf("unexpected hint: %q", d.Hint)
			}
		}
	})

	t.Run("aliased_h_import", func(t *testing.T) {
		src := `package ui

import html "github.com/monstercameron/GoWebFrameWerks/h"

func Bad() html.Node {
	return html.Span(html.On("click", func(_ html.Event) {}), html.T("Go"))
}
`
		fset, f := parseVetSnippet(t, "ui/aliased.go", src)
		diags := checkA11Y(fset, f, "ui/aliased.go")
		if len(diags) != 1 || diags[0].Code != "FW-VET-A11Y-CLICK-DIV" {
			t.Fatalf("got %+v, want 1 FW-VET-A11Y-CLICK-DIV", diags)
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/good_click.go", `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func GoodClickable(ctx context.Context, props []h.Item) h.Node {
	dlg := a11y.NewDialog(ctx, a11y.DialogOptions{})
	return h.Div(
		// Native button is preferred.
		h.Button(h.Click(func() {}), h.T("Action")),
		// Explicit role suppresses warning.
		h.Div(h.Role("button"), h.TabIndex(0), h.Click(func() {}), h.OnKeyDown(func(_ h.Event) {}), h.T("Custom")),
		// Pointer-only dismiss backdrop explicitly hidden from assistive tech suppresses warning.
		h.Div(h.Aria("hidden", "true"), h.Click(func() {})),
		h.Div(h.AriaHidden(true), h.OnClick(func() {})),
		// Explicit Attr("role", ...) or Attr("tabindex", ...) suppresses warning.
		h.Span(h.Attr("role", "button"), h.Click(func() {}), h.T("Attr role")),
		h.Div(h.TabIndex(0), h.On("click", func(_ h.Event) {}), h.T("TabIndex")),
		// a11y widget item suppresses warning.
		h.Div(dlg.Backdrop(), h.On("click", func(_ h.Event) {})),
		h.Div(a11y.SkipLink("main", "Skip"), h.Click(func() {})),
		// Variadic spread props may supply role/tabindex.
		h.Div(props...),
		// Non-click event on Div is fine.
		h.Div(h.OnMouseEnter(func(_ h.Event) {}), h.T("Hoverable")),
	)
}
`)
		// Non-h package file with local h.Div must be ignored.
		writeTempGoFile(t, dir, "other/not_h.go", `package other

type fakeH struct{}
func (fakeH) Div(args ...any) any { return nil }
func (fakeH) OnClick(fn func()) any { return nil }

func UseFake(h fakeH) any {
	return h.Div(h.OnClick(func() {}))
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-CLICK-DIV"); got != 0 {
			t.Fatalf("expected 0 FW-VET-A11Y-CLICK-DIV diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetA11YImgAlt(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_img.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

var avatarStyle = css.Style(css.Width(css.Px(32)))

func BadImages() h.Node {
	return h.Div(
		h.Img(h.Src("/logo.png")),
		h.Img(avatarStyle, h.Src("/avatar.jpg"), h.Width("32")),
		h.Img(h.Src("/x.png"), h.AriaHidden(false)),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-IMG-ALT"); got != 3 {
			t.Fatalf("got %d FW-VET-A11Y-IMG-ALT diagnostics, want 3: %+v", got, res.Diagnostics)
		}
		for _, d := range res.Diagnostics {
			if d.Code != "FW-VET-A11Y-IMG-ALT" {
				continue
			}
			if d.Severity != "warning" {
				t.Errorf("expected warning severity, got %q", d.Severity)
			}
			if !strings.Contains(d.Hint, `h.Alt("description")`) || !strings.Contains(d.Hint, `h.Alt("")`) {
				t.Errorf("unexpected hint: %q", d.Hint)
			}
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/good_img.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func GoodImages(altSig *rx.Signal[string], extra []h.Item) h.Node {
	return h.Div(
		h.Img(h.Src("/logo.png"), h.Alt("Brand logo")),
		h.Img(h.Src("/divider.png"), h.Alt("")),
		h.Img(h.Src("/photo.png"), h.Attr("alt", "Team photo")),
		h.Img(h.Src("/dyn.png"), h.BindAttr("alt", altSig.Get)),
		h.Img(h.Src("/decor1.png"), h.AriaHidden(true)),
		h.Img(h.Src("/decor2.png"), h.Aria("hidden", "true")),
		h.Img(h.Src("/decor3.png"), h.Role("presentation")),
		h.Img(h.Src("/decor4.png"), h.Role("none")),
		h.Img(h.Src("/decor5.png"), h.Attr("role", "presentation")),
		h.Img(h.Items(h.Src("/grouped.png"), h.Alt("Grouped"))),
		h.Img(extra...),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-IMG-ALT"); got != 0 {
			t.Fatalf("expected 0 FW-VET-A11Y-IMG-ALT diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetA11YButtonLabel(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_button.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

var iconBtnStyle = css.Style(css.Padding(css.Px(8)))

func BadButtons() h.Node {
	return h.Div(
		// Empty button.
		h.Button(),
		// Only event handler and type.
		h.Button(h.Type("button"), h.Click(func() {})),
		// Icon-only SVG button without aria-label or title.
		h.Button(
			iconBtnStyle,
			tw.Class("rounded p-2"),
			h.Type("button"),
			h.Click(func() {}),
			h.Svg(h.ViewBox("0 0 24 24"), h.Path(h.D("M6 18L18 6"))),
		),
		// Decorative empty-alt img inside button without aria-label.
		h.Button(
			h.Click(func() {}),
			h.Img(h.Src("/icon.png"), h.Alt("")),
		),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-BUTTON-LABEL"); got != 4 {
			t.Fatalf("got %d FW-VET-A11Y-BUTTON-LABEL diagnostics, want 4: %+v", got, res.Diagnostics)
		}
		for _, d := range res.Diagnostics {
			if d.Code == "FW-VET-A11Y-BUTTON-LABEL" && d.Severity != "warning" {
				t.Errorf("expected warning severity, got %q", d.Severity)
			}
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/good_button.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func renderIconWithLabel() h.Item { return h.T("Icon") }

func GoodButtons(sig *rx.Signal[string], childNode h.Node, triggerItems []h.Item) h.Node {
	return h.Div(
		// Explicit text builders.
		h.Button(h.Type("button"), h.T("Save")),
		h.Button(h.Text("Submit")),
		h.Button(h.TextSignal(sig)),
		h.Button(h.TextF("Count: %d", 1)),
		h.Button(h.BindText(sig.Get)),
		h.Button(h.Int(42)),
		// Accessible label attributes.
		h.Button(h.AriaLabel("Close modal"), h.Svg(h.Path(h.D("M0 0")))),
		h.Button(h.AriaLabelledBy("dialog-title"), h.Click(func() {})),
		h.Button(h.TitleAttr("Delete item"), h.Svg(h.Path(h.D("M0 0")))),
		h.Button(h.Title(h.T("Info")), h.Svg(h.Path(h.D("M0 0")))),
		h.Button(h.Aria("label", "Toggle menu"), h.Click(func() {})),
		h.Button(h.Attr("aria-label", "Refresh"), h.Click(func() {})),
		h.Button(h.BindAttr("aria-label", sig.Get), h.Click(func() {})),
		// Child SVG with Title or Img with non-empty Alt.
		h.Button(h.Click(func() {}), h.Svg(h.Title(h.T("Close")), h.Path(h.D("M0 0")))),
		h.Button(h.Click(func() {}), h.Img(h.Src("/close.png"), h.Alt("Close"))),
		// Helper, variable, slice spread, or child element that may supply text -> zero false positives.
		h.Button(tw.Class("p-2"), childNode),
		h.Button(h.Click(func() {}), renderIconWithLabel()),
		h.Button(triggerItems...),
		h.Button(h.Click(func() {}), h.Span(h.T("Nested text"))),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-BUTTON-LABEL"); got != 0 {
			t.Fatalf("expected 0 FW-VET-A11Y-BUTTON-LABEL diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetEffectSSRServerOnly(t *testing.T) {
	t.Run("native_and_http_handler_true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "server/ssr_native.go", `package server

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func RenderServer(ctx context.Context) {
	sig := rx.New("init")
	rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
		sig.Set("never-runs-in-ssr")
	})
}

// Even if a *_native.go component also matches checkEffectSSR, we must not emit duplicate diagnostics.
func ComponentNative(ctx context.Context) h.Node {
	sig := rx.New("a")
	rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {
		sig.Set("b")
	})
	return h.Div(h.T(sig.Peek()))
}
`)
		writeTempGoFile(t, dir, "server/handler.go", `package server

import (
	"context"
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func PageHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {})
	_ = w
}

func MakeHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rx.Effect(r.Context(), func(_ context.Context, _ *rx.Track) {})
		_ = w
	})
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-EFFECT-SSR"); got != 4 {
			t.Fatalf("got %d FW-VET-EFFECT-SSR diagnostics, want 4: %+v", got, res.Diagnostics)
		}
		for _, d := range res.Diagnostics {
			if d.Code != "FW-VET-EFFECT-SSR" {
				continue
			}
			if d.Severity != "warning" {
				t.Errorf("expected warning severity, got %q", d.Severity)
			}
			if !strings.Contains(d.Hint, "rx.WatchSync") || !strings.Contains(d.Hint, "rx.NewMemo") {
				t.Errorf("expected WatchSync/NewMemo hint, got %q", d.Hint)
			}
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "server/ssr_clean_native.go", `package server

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func RenderClean(ctx context.Context) string {
	src := rx.New("hello")
	out := rx.New("")
	rx.WatchSync(ctx, func(t *rx.Track) {
		out.Set(src.Get(t) + "!")
	})
	memo := rx.NewMemo(func(t *rx.Track) string {
		return out.Get(t)
	})
	return memo.Peek()
}
`)
		writeTempGoFile(t, dir, "server/mixed_client.go", `package server

import (
	"context"
	"net/http"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Non-HTTP helper in a file that imports net/http should not be flagged by HTTP handler check.
func setupClientHelper(ctx context.Context) {
	rx.Effect(ctx, func(_ context.Context, _ *rx.Track) {})
}

func HealthHandler(w http.ResponseWriter, r *http.Request) {
	_, _ = w.Write([]byte("ok"))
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

func TestVetTWAriaVariantsAndGradients(t *testing.T) {
	t.Run("valid_aria_variants_and_gradients", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/tw_aria_grad.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func HeroBanner() h.Node {
	return h.Div(
		tw.Class("bg-gradient-to-r from-blue-600 via-indigo-500 to-purple-600"),
		tw.Class("bg-gradient-to-br from-[#0f172a]/50 via-slate-800/80 to-transparent"),
		tw.Class("bg-gradient-to-t from-[color:var(--accent)] via-none bg-none"),
		tw.Class("aria-expanded:bg-blue-600 aria-selected:font-bold aria-disabled:opacity-50"),
		tw.Class("dark:md:aria-pressed:text-white aria-current:underline aria-[sort=ascending]:text-blue-500 aria-[current='page']:font-semibold"),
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

	t.Run("invalid_aria_and_gradient_tokens_rejected", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/tw_aria_grad_bad.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/css/tw"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func BadBanner() h.Node {
	return h.Div(
		tw.Class("bg-gradient-to-z from-blu-600 via-notacolor aria-[url(x)]:flex"),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-TW-CLASS"); got != 4 {
			t.Fatalf("expected 4 FW-VET-TW-CLASS diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetA11YExistingRepoClean(t *testing.T) {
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
	for _, d := range res.Diagnostics {
		switch d.Code {
		case "FW-VET-A11Y-IMG-ALT", "FW-VET-A11Y-BUTTON-LABEL", "FW-VET-EFFECT-SSR":
			t.Errorf("unexpected vet diagnostic on existing repo: %+v", d)
		case "FW-VET-A11Y-CLICK-DIV":
			if strings.HasPrefix(d.File, "examples/") || strings.HasPrefix(d.File, "site/") {
				t.Errorf("unexpected FW-VET-A11Y-CLICK-DIV diagnostic in examples/ or site/: %+v", d)
			}
		}
	}
}

func TestVetA11yClickNonInteractive(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_click_ni.go", `package ui

import "github.com/monstercameron/GoWebFrameWerks/h"

func BadClickNonInteractive() h.Node {
	return h.Div(
		h.Div(h.OnClick(func(_ h.Event) {}), h.T("Div")),
		h.Span(h.OnClick(func(_ h.Event) {}), h.T("Span")),
		h.P(h.OnClick(func(_ h.Event) {}), h.T("P")),
		h.Li(h.OnClick(func(_ h.Event) {}), h.T("Li")),
		h.Section(h.OnClick(func(_ h.Event) {}), h.T("Section")),
		h.Article(h.OnClick(func(_ h.Event) {}), h.T("Article")),
		h.Header(h.OnClick(func(_ h.Event) {}), h.T("Header")),
		h.Footer(h.OnClick(func(_ h.Event) {}), h.T("Footer")),
		h.Main(h.OnClick(func(_ h.Event) {}), h.T("Main")),
		h.Img(h.Src("/a.png"), h.Alt("A"), h.OnClick(func(_ h.Event) {})),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-CLICK-NON-INTERACTIVE"); got != 10 {
			t.Fatalf("got %d FW-VET-A11Y-CLICK-NON-INTERACTIVE diagnostics, want 10: %+v", got, res.Diagnostics)
		}
		const wantHint = `Use h.Button(...) for clickable actions, or add h.Role("button"), h.TabIndex(0), and keyboard handling (h.OnKeyDown).`
		for _, d := range res.Diagnostics {
			if d.Code != "FW-VET-A11Y-CLICK-NON-INTERACTIVE" {
				continue
			}
			if d.Severity != "warning" {
				t.Errorf("expected warning severity, got %q", d.Severity)
			}
			if d.Hint != wantHint {
				t.Errorf("hint = %q, want %q", d.Hint, wantHint)
			}
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/good_click_ni.go", `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func GoodClickNonInteractive(ctx context.Context, props []h.Item) h.Node {
	dlg := a11y.NewDialog(ctx, a11y.DialogOptions{})
	return h.Div(
		h.Button(h.OnClick(func(_ h.Event) {}), h.T("Native")),
		h.Div(h.Role("button"), h.OnClick(func(_ h.Event) {}), h.T("Role")),
		h.Span(h.TabIndex(0), h.OnClick(func(_ h.Event) {}), h.T("TabIndex")),
		h.P(h.OnKeyDown(func(_ h.Event) {}), h.OnClick(func(_ h.Event) {}), h.T("KeyDown")),
		h.Li(h.OnKeyUp(func(_ h.Event) {}), h.OnClick(func(_ h.Event) {}), h.T("KeyUp")),
		h.Section(dlg.Backdrop(), h.OnClick(func(_ h.Event) {})),
		h.Article(props...),
		h.Div(h.OnClick(func(_ h.Event) {}), props...),
		h.Img(h.Src("/x.png"), h.Alt("X"), h.Role("button"), h.OnClick(func(_ h.Event) {})),
		h.Header(h.OnMouseEnter(func(_ h.Event) {})),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-CLICK-NON-INTERACTIVE"); got != 0 {
			t.Fatalf("expected 0 FW-VET-A11Y-CLICK-NON-INTERACTIVE diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetA11yInputLabel(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_input.go", `package ui

import "github.com/monstercameron/GoWebFrameWerks/h"

func BadInputs() h.Node {
	return h.Div(
		h.Input(h.Type("text"), h.Placeholder("Email")),
		h.Textarea(h.Placeholder("Notes")),
		h.Select(h.Name("country")),
		// Sibling label (not wrapping input and no h.ID) should still warn.
		h.Label(h.T("Name")),
		h.Input(h.Type("text")),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-INPUT-LABEL"); got != 4 {
			t.Fatalf("got %d FW-VET-A11Y-INPUT-LABEL diagnostics, want 4: %+v", got, res.Diagnostics)
		}
		const wantHint = `Associate a label via h.Label(...), h.ID(...) + h.For(...), h.AriaLabel(...), or h.AriaLabelledBy(...).`
		for _, d := range res.Diagnostics {
			if d.Code != "FW-VET-A11Y-INPUT-LABEL" {
				continue
			}
			if d.Severity != "warning" {
				t.Errorf("expected warning severity, got %q", d.Severity)
			}
			if d.Hint != wantHint {
				t.Errorf("hint = %q, want %q", d.Hint, wantHint)
			}
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/good_input.go", `package ui

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/h"
)

func GoodInputs(ctx context.Context, bound h.BoundField, props []h.Item) h.Node {
	cb := a11y.NewCombobox(ctx, a11y.ComboboxOptions{})
	return h.Div(
		// Skipped input types.
		h.Input(h.Type("hidden"), h.Name("csrf")),
		h.Input(h.Type("submit"), h.Value("Go")),
		h.Input(h.Type("button"), h.Value("Click")),
		h.Input(h.Type("reset"), h.Value("Clear")),
		h.Input(h.Attr("type", "hidden")),
		// Explicit label/name attributes.
		h.Input(h.ID("email"), h.Type("email")),
		h.Input(h.Attr("id", "username")),
		h.Input(h.Attr("aria-label", "Search")),
		h.Input(h.Attr("aria-labelledby", "heading-id")),
		h.Input(h.Aria("label", "Filter")),
		h.Input(h.Aria("labelledby", "filter-title")),
		h.Input(h.TitleAttr("Sort column")),
		h.Textarea(h.AriaLabel("Bio")),
		h.Select(h.AriaLabelledBy("role-label")),
		h.Input(h.Title("Tooltip")),
		// BindField / a11y widget / variadic spread.
		h.Input(h.BindField(bound)),
		h.Input(cb.Input()),
		h.Input(props...),
		h.Textarea(props...),
		h.Select(props...),
		// Directly nested inside h.Label (direct and wrapped in h.Span / h.Items).
		h.Label(h.T("Email"), h.Input(h.Type("email"))),
		h.Label(h.Span(h.T("Bio")), h.Textarea()),
		h.Label(h.Items(h.T("Role"), h.Select())),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-INPUT-LABEL"); got != 0 {
			t.Fatalf("expected 0 FW-VET-A11Y-INPUT-LABEL diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetA11yAnchorHref(t *testing.T) {
	t.Run("true_positives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/bad_anchor.go", `package ui

import "github.com/monstercameron/GoWebFrameWerks/h"

func BadAnchors() h.Node {
	return h.Div(
		h.A(h.OnClick(func(_ h.Event) {}), h.T("No href")),
		h.A(h.Href("#"), h.OnClick(func(_ h.Event) {}), h.T("Hash href")),
		h.A(h.Href(""), h.OnClick(func(_ h.Event) {}), h.T("Empty href")),
		h.A(h.Attr("href", "#"), h.Click(func() {}), h.T("Attr hash")),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-ANCHOR-HREF"); got != 4 {
			t.Fatalf("got %d FW-VET-A11Y-ANCHOR-HREF diagnostics, want 4: %+v", got, res.Diagnostics)
		}
		const wantHint = `Use h.Button(...) for click actions that do not navigate, or provide a real h.Href(...).`
		for _, d := range res.Diagnostics {
			if d.Code != "FW-VET-A11Y-ANCHOR-HREF" {
				continue
			}
			if d.Severity != "warning" {
				t.Errorf("expected warning severity, got %q", d.Severity)
			}
			if d.Hint != wantHint {
				t.Errorf("hint = %q, want %q", d.Hint, wantHint)
			}
		}
	})

	t.Run("clean_negatives", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "ui/good_anchor.go", `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func GoodAnchors(dest string, hrefSig *rx.Signal[string], props []h.Item) h.Node {
	return h.Div(
		h.A(h.Href("/dashboard"), h.OnClick(func(_ h.Event) {}), h.T("Dashboard")),
		h.A(h.Href(dest), h.OnClick(func(_ h.Event) {}), h.T("Dynamic")),
		h.A(h.BindAttr("href", hrefSig.Get), h.OnClick(func(_ h.Event) {}), h.T("Bound")),
		h.A(h.Role("button"), h.OnClick(func(_ h.Event) {}), h.T("Role button")),
		h.A(h.Attr("role", "button"), h.Href("#"), h.OnClick(func(_ h.Event) {}), h.T("Attr button")),
		h.A(h.Href("#"), h.T("No click handler")),
		h.A(h.OnClick(func(_ h.Event) {}), props...),
	)
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-A11Y-ANCHOR-HREF"); got != 0 {
			t.Fatalf("expected 0 FW-VET-A11Y-ANCHOR-HREF diagnostics, got %d: %+v", got, res.Diagnostics)
		}
	})
}

func TestVetA11yWarningsStandaloneAndSkipsTests(t *testing.T) {
	src := `package ui

import "github.com/monstercameron/GoWebFrameWerks/h"

func AllFour() h.Node {
	return h.Div(
		h.Img(h.Src("/pic.png")),
		h.P(h.OnClick(func(_ h.Event) {}), h.T("Click")),
		h.Input(h.Type("text")),
		h.A(h.Href("#"), h.OnClick(func(_ h.Event) {}), h.T("Action")),
	)
}
`
	fset, f := parseVetSnippet(t, "ui/all_four.go", src)
	var diags []diag.Diagnostic
	checkA11yWarnings(fset, f, "ui/all_four.go", &diags)
	if len(diags) != 4 {
		t.Fatalf("got %d diagnostics from checkA11yWarnings, want 4: %+v", len(diags), diags)
	}
	wantCodes := map[string]bool{
		"FW-VET-A11Y-IMG-ALT":               false,
		"FW-VET-A11Y-CLICK-NON-INTERACTIVE": false,
		"FW-VET-A11Y-INPUT-LABEL":           false,
		"FW-VET-A11Y-ANCHOR-HREF":           false,
	}
	for _, d := range diags {
		if d.Severity != "warning" {
			t.Errorf("code %s severity = %q, want warning", d.Code, d.Severity)
		}
		if _, ok := wantCodes[d.Code]; ok {
			wantCodes[d.Code] = true
		}
	}
	for code, seen := range wantCodes {
		if !seen {
			t.Errorf("missing expected diagnostic code %s", code)
		}
	}

	// Ensure RunVet skips _test.go files.
	dir := t.TempDir()
	writeTempGoFile(t, dir, "ui/all_four_test.go", src)
	res, err := RunVet(dir)
	if err != nil {
		t.Fatalf("RunVet() err = %v", err)
	}
	if len(res.Diagnostics) != 0 {
		t.Fatalf("expected 0 diagnostics for _test.go file, got %+v", res.Diagnostics)
	}
}
