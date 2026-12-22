//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// fragmentNode builds a RawFragment and reports false when it was rejected. A
// dev build panics on rejection, and a production build renders None.
func fragmentNode(safe sanitize.SafeHTML) (n h.Node, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	n = h.RawFragment(safe)
	_, none := n.(view.NoneNode)
	return n, !none
}

// FuzzRawFragmentMarkers checks two properties. Sanitizer output is never
// rejected. Any markup that is accepted renders with exactly one start marker
// and one end marker, with the markup between them unchanged, so content cannot
// forge a marker or move the end of the run.
func FuzzRawFragmentMarkers(f *testing.F) {
	for _, seed := range []string{
		"", "<p>a</p>", "<!--fw:rf-->", "<p>open", "</p>", "<a title=\"x>",
		"<!--$--><span>x</span>", "<tr><td>1</td></tr>", "a < b", "<!--/fw:rf-->",
		"<style>x</style>", "<br/>", "text <b>bold</b> tail", "<p>a</div>",
	} {
		f.Add(seed)
	}
	const start, end = "<!--fw:rf-->", "<!--/fw:rf-->"
	f.Fuzz(func(t *testing.T, raw string) {
		safe := sanitize.HTML(raw, sanitize.DefaultPolicy())
		if _, ok := fragmentNode(safe); !ok {
			t.Fatalf("sanitizer output %q was rejected", safe.String())
		}
		n, ok := fragmentNode(sanitize.TrustedHTML(raw))
		if !ok {
			return
		}
		out := app.RenderNodeSSR(context.Background(), h.Div(n), nil, nil, nil)
		want := start + raw + end
		if got := strings.Count(out, start); got != 1 {
			t.Fatalf("got %d start markers in %s, want 1", got, out)
		}
		if got := strings.Count(out, end); got != 1 {
			t.Fatalf("got %d end markers in %s, want 1", got, out)
		}
		if !strings.Contains(out, want) {
			t.Fatalf("got %s, want the markup %q between markers", out, raw)
		}
	})
}
