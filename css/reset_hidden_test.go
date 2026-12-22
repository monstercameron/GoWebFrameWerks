package css_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func TestResetEmitsHiddenDisplayNoneImportant(t *testing.T) {
	const wantHidden = `@layer fw-reset{[hidden]{display:none!important}}`

	// Even an empty css.Reset() must emit the [hidden] reset rule in @layer fw-reset.
	emptyRendered := css.RenderGlobalCSS([]css.GlobalRule{css.Reset()})
	if emptyRendered != wantHidden {
		t.Fatalf("Reset() rendered %q, want %q", emptyRendered, wantHidden)
	}

	// Reset with base declarations and variants must preserve them and include [hidden].
	withRules := css.RenderGlobalCSS([]css.GlobalRule{
		css.Reset(
			css.BoxSizing("border-box"),
			css.Margin(css.Zero),
			css.ReducedMotion(css.Transition("none")),
		),
	})
	for _, want := range []string{
		`@layer fw-reset{*,*::before,*::after{box-sizing:border-box;margin:0}@media (prefers-reduced-motion: reduce){*{transition:none}}`,
		"[hidden]{display:none!important}}",
	} {
		if !strings.Contains(withRules, want) {
			t.Errorf("Reset(rules...) missing %q in:\n%s", want, withRules)
		}
	}

	// In Sink.Render(), @layer fw-reset{[hidden]{display:none!important}} must appear
	// after LayerPrelude and before @layer fw-base display utilities.
	sink := css.NewSink(css.Reset(css.BoxSizing("border-box")))
	sink.AddEntries(css.Style(css.DisplayFlex()).StyleEntries())
	out := sink.Render()

	idxPrelude := strings.Index(out, css.LayerPrelude)
	idxHidden := strings.Index(out, "[hidden]{display:none!important}}")
	idxBase := strings.Index(out, "@layer fw-base{")
	if idxPrelude != 0 || idxHidden < 0 || idxBase < 0 || !(idxHidden < idxBase) {
		t.Fatalf("unexpected Sink.Render() ordering (prelude=%d hidden=%d base=%d):\n%s",
			idxPrelude, idxHidden, idxBase, out)
	}
}
