//go:build !js || !wasm

package markdown

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// ssr renders the node that build returns as a server does.
func ssr(t testing.TB, build func(ctx context.Context) h.Node) string {
	t.Helper()
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	return app.RenderNodeSSR(ctx, build(ctx), css.NewSink(), head.NewCollector(), map[string]*strings.Builder{})
}

func ssrNodes(t testing.TB, src string, opts ...Option) string {
	t.Helper()
	return ssr(t, func(ctx context.Context) h.Node {
		n, _, err := Nodes(ctx, []byte(src), opts...)
		if err != nil {
			t.Fatalf("Nodes(%q): %v", src, err)
		}
		return n
	})
}

func ssrLive(t testing.TB, src string, opts ...Option) string {
	t.Helper()
	return ssr(t, func(ctx context.Context) h.Node { return Live(ctx, rx.New(src).Get, opts...) })
}

// TestServerOutputMatchesRender renders Nodes and Live on the server and compares
// their structure with the HTML of Render.
func TestServerOutputMatchesRender(t *testing.T) {
	optionSets := map[string][]Option{
		"defaults": nil,
		"options":  {WithHeadingLevel(2), WithIDPrefix("x-"), WithImages(ImagesAsLinks)},
		"sizes":    {WithImageSize(func(string) (int, int, bool) { return 3, 4, true })},
	}
	for name, opts := range optionSets {
		t.Run(name, func(t *testing.T) {
			for _, src := range slices.Concat(parityCorpus, hostileInputs) {
				want, _ := render(t, src, append([]Option{WithBareLinks(true)}, opts...)...)
				assertSameStructure(t, src, ssrNodes(t, src, opts...), want)
				assertSameStructure(t, src, ssrLive(t, src, opts...), want)
			}
		})
	}
}

func TestImageSourceIsSetLast(t *testing.T) {
	got := ssrNodes(t, "![a](/x.png){width=1 height=2}")
	if strings.Index(got, "src=") < strings.Index(got, `loading="lazy"`) {
		t.Fatalf("src comes before loading: %s", got)
	}
}
