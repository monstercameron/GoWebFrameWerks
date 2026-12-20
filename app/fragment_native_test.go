//go:build !js || !wasm

package app

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func always(*rx.Track) bool { return true }

func TestRenderFragmentEscapesTextAndAttributes(t *testing.T) {
	payload := `<script>alert("x")</script>&`
	result, err := (&App{}).RenderFragment(context.Background(),
		h.Div(h.TitleAttr(`a" onmouseover="evil()`), h.T(payload)))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"<script>", `" onmouseover="`} {
		if strings.Contains(result.HTML, bad) {
			t.Errorf("HTML contains unescaped %q: %s", bad, result.HTML)
		}
	}
	if want := "&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt;&amp;"; !strings.Contains(result.HTML, want) {
		t.Errorf("HTML got %q, want it to contain %q", result.HTML, want)
	}
}

func TestRenderFragmentHasNoDocumentOrHydrationState(t *testing.T) {
	result, err := (&App{}).RenderFragment(context.Background(),
		h.Div(h.If(always, func(context.Context) h.Node { return h.T("row") })))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"<!DOCTYPE", "<html", "<head", "<body", "<script", "__fw_boot", "data-fw", "persist"} {
		if strings.Contains(result.HTML, forbidden) {
			t.Errorf("HTML contains %q: %s", forbidden, result.HTML)
		}
	}
}

func TestRenderFragmentRejectsDocumentNodes(t *testing.T) {
	tests := []struct {
		name string
		node h.Node
	}{
		{"html attribute", h.Fragment(h.HTMLAttr("data-locale", "fr"), h.Div())},
		{"head title in element", h.Div(head.Title("t"))},
		{"head meta in fragment", h.Fragment(head.Meta("description", "d"), h.Div())},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := (&App{}).RenderFragment(context.Background(), tc.node)
			code, ok := errcode.CodeOf(err)
			if err == nil || !ok || code != errcode.AppInvalidConfig {
				t.Fatalf("error got %v, want coded document node rejection", err)
			}
		})
	}
}

func TestRenderFragmentContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (&App{}).RenderFragment(ctx, h.Div()); err == nil {
		t.Fatal("got nil error, want context cancellation")
	}
}

func TestRenderFragmentLocale(t *testing.T) {
	b := i18n.NewBundle("en")
	b.AddMessages("en", map[string]string{"hi": "hello"})
	b.AddMessages("fr", map[string]string{"hi": "bonjour <b>"})
	for locale, want := range map[string]string{"en": "<p>hello</p>", "fr": "<p>bonjour &lt;b&gt;</p>"} {
		t.Run(locale, func(t *testing.T) {
			ctx := i18n.WithBundle(i18n.WithLocale(context.Background(), locale), b)
			node := h.If(always, func(ctx context.Context) h.Node { return h.P(h.T(i18n.T(ctx, "hi"))) })
			result, err := (&App{}).RenderFragment(ctx, node)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(result.HTML, want) {
				t.Errorf("HTML got %q, want it to contain %q", result.HTML, want)
			}
		})
	}
}

func TestRenderFragmentConcurrentScopesAndCSS(t *testing.T) {
	a := &App{}
	const count = 32
	type out struct {
		res FragmentResult
		err error
	}
	outs := make([]out, count)
	colors := make([]string, count)
	var wg sync.WaitGroup
	for i := range count {
		colors[i] = "#" + strconv.FormatInt(int64(0x100000+i*7919), 16)
		wg.Add(1)
		go func() {
			defer wg.Done()
			node := h.Div(css.Style(css.Color(colors[i])),
				h.If(always, func(ctx context.Context) h.Node {
					return h.Span(h.ID(a11y.UseID(ctx, "f")), h.T(strconv.Itoa(i)))
				}),
				h.If(always, func(ctx context.Context) h.Node {
					return h.Span(h.ID(a11y.UseID(ctx, "f")))
				}))
			outs[i].res, outs[i].err = a.RenderFragment(context.Background(), node)
		}()
	}
	wg.Wait()
	for i, o := range outs {
		if o.err != nil {
			t.Fatalf("render %d: %v", i, o.err)
		}
		if !strings.Contains(o.res.HTML, `id="f-1"`) || !strings.Contains(o.res.HTML, `id="f-2"`) || strings.Contains(o.res.HTML, `id="f-3"`) {
			t.Errorf("render %d HTML got %q, want ids f-1 and f-2 only", i, o.res.HTML)
		}
		if !strings.Contains(o.res.CSS, colors[i]) {
			t.Errorf("render %d CSS got %q, want color %s", i, o.res.CSS, colors[i])
		}
		for j := range count {
			if j != i && strings.Contains(o.res.CSS, colors[j]) {
				t.Errorf("render %d CSS leaked color of render %d", i, j)
			}
		}
	}
}
