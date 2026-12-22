package a11y

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// skipLinkCSS returns the complete CSS text of every style item on the link.
func skipLinkCSS(t *testing.T, node h.Node) string {
	t.Helper()
	el, ok := node.(*view.ElementNode)
	if !ok {
		t.Fatalf("got %T, want *view.ElementNode", node)
	}
	var b strings.Builder
	for _, item := range el.Items {
		si, ok := item.(view.StyleItem)
		if !ok {
			continue
		}
		for _, e := range si.StyleEntries() {
			b.WriteString(e.CSS)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func TestSkipLinkReadsThemeTokensWithFallbacks(t *testing.T) {
	got := skipLinkCSS(t, SkipLink("main", "Skip"))
	for _, want := range []string{
		"var(--fw-fg, #111827)",
		"var(--fw-bg, #ffffff)",
		"var(--fw-radius-sm, 6px)",
		"var(--fw-space-md, 16px)",
		"var(--fw-space-sm, 8px)",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("skip link CSS missing %q:\n%s", want, got)
		}
	}
}

func TestSkipLinkTokenNamesMatchTokenSet(t *testing.T) {
	// The references above must name custom properties that css.NewTokens emits
	// for prefix "fw", so an app's theme overrides them.
	ts := css.NewTokens("fw",
		css.VarDecl{Name: "fg", Value: "#111827"},
		css.VarDecl{Name: "bg", Value: "#ffffff"},
		css.VarDecl{Name: "radius-sm", Value: "6px"},
		css.VarDecl{Name: "space-sm", Value: "8px"},
		css.VarDecl{Name: "space-md", Value: "16px"},
	)
	emitted := make(map[string]bool)
	for _, d := range ts.Decls() {
		emitted[d.Name] = true
	}
	for _, name := range []string{"--fw-fg", "--fw-bg", "--fw-radius-sm", "--fw-space-sm", "--fw-space-md"} {
		if !emitted[name] {
			t.Fatalf("token set does not emit %s; emitted %v", name, emitted)
		}
	}
}

func TestSkipLinkWithOverrideAppliesAfterDefault(t *testing.T) {
	plain := skipLinkCSS(t, SkipLinkWith("main", "Skip", nil))
	if plain != skipLinkCSS(t, SkipLink("main", "Skip")) {
		t.Fatalf("SkipLinkWith(nil) CSS differs from SkipLink CSS")
	}

	over := skipLinkCSS(t, SkipLinkWith("main", "Skip", css.Style(css.Focus(css.Bg("#123456")))))
	if !strings.Contains(over, "#123456") {
		t.Fatalf("override declaration missing from CSS:\n%s", over)
	}
	if !strings.Contains(over, "var(--fw-fg, #111827)") {
		t.Fatalf("override dropped the theme default:\n%s", over)
	}
}
