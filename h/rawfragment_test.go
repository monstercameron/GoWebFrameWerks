//go:build !js || !wasm

package h_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func renderFragment(t *testing.T, safe sanitize.SafeHTML) string {
	t.Helper()
	return app.RenderNodeSSR(context.Background(), h.Div(h.ID("box"), h.RawFragment(safe)), nil, nil, nil)
}

func TestRawFragmentServerRenderWritesBetweenMarkersWithoutWrapper(t *testing.T) {
	out := renderFragment(t, sanitize.HTML("<p>one</p><p>two</p>", sanitize.DefaultPolicy()))
	want := `<div id="box"><!--fw:rf--><p>one</p><p>two</p><!--/fw:rf--></div>`
	if !strings.Contains(out, want) {
		t.Fatalf("got %s, want %s", out, want)
	}
}

func TestRawFragmentEdgeCasesRender(t *testing.T) {
	for _, tc := range []struct {
		name string
		html string
	}{
		{"nothing", ""},
		{"text at the edges", "lead <b>bold</b> tail"},
		{"several roots", "<p>a</p>tail<hr>"},
		{"table rows", "<tr><td>1</td></tr><tr><td>2</td></tr>"},
		{"marker-looking comment", "<!--$--><span>x</span>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderFragment(t, sanitize.TrustedHTML(tc.html))
			if !strings.Contains(out, "<!--fw:rf-->"+tc.html+"<!--/fw:rf-->") {
				t.Fatalf("got %s, want the markup between markers", out)
			}
		})
	}
}

func TestRawFragmentAcceptsSanitizerOutputAndMarkerLookalikeComments(t *testing.T) {
	for _, html := range []string{
		"",
		"<p>a <em>b</em> c</p>",
		"<ul><li>x</li><li>y</li></ul>",
		"<table><tbody><tr><td>1</td></tr></tbody></table>",
		"<!--$--><span>x</span><!-- fw -->",
		"<img src=\"/a.png\" alt=\"a > b\">",
	} {
		renderFragment(t, sanitize.TrustedHTML(html))
	}
}
