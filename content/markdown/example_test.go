//go:build !js || !wasm

package markdown_test

import (
	"context"
	"fmt"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/content"
	"github.com/monstercameron/GoWebFrameWerks/content/markdown"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// exampleTB lets an example mount a view outside a test.
type exampleTB struct {
	testing.TB
	cleanups []func()
}

func (e *exampleTB) Helper()                           {}
func (e *exampleTB) Cleanup(fn func())                 { e.cleanups = append(e.cleanups, fn) }
func (e *exampleTB) Errorf(format string, args ...any) { panic(fmt.Sprintf(format, args...)) }
func (e *exampleTB) Fatalf(format string, args ...any) { panic(fmt.Sprintf(format, args...)) }
func (e *exampleTB) runCleanups() {
	for i := len(e.cleanups) - 1; i >= 0; i-- {
		e.cleanups[i]()
	}
}

func ExampleRender() {
	html, meta, err := markdown.Render([]byte("# Hello\n\nA *short* post.\n\n## Details\n"))
	if err != nil {
		panic(err)
	}
	fmt.Println(html.String())
	for _, h := range meta.TOC {
		fmt.Println(h.Level, h.ID, h.Text)
	}
	fmt.Println(meta.Excerpt)
	fmt.Println(meta.WordCount, meta.ReadingMinutes)
	// Output:
	// <h1 id="hello"><a href="#hello">Hello</a></h1>
	// <p>A <em>short</em> post.</p>
	// <h2 id="details"><a href="#details">Details</a></h2>
	//
	// 1 hello Hello
	// 2 details Details
	// Hello A short post. Details
	// 5 1
}

func ExampleLoader() {
	fsys := fstest.MapFS{
		"posts/intro.md": {Data: []byte("---\ntitle: Intro\n---\nWelcome to *Werks*.\n")},
	}
	type post struct{ Title string }
	posts, err := content.LoadCollection(fsys, "posts", markdown.Loader(func(fm map[string]any) (post, error) {
		title, _ := fm["title"].(string)
		return post{Title: title}, nil
	}), nil)
	if err != nil {
		panic(err)
	}
	e, _ := posts.Get("intro")
	fmt.Println(e.Data.Data.Title, e.Data.HTML.String())
	// Output:
	// Intro <p>Welcome to <em>Werks</em>.</p>
}

// A note that is shown once needs no reactive source.
func ExampleNodes() {
	tb := &exampleTB{}
	defer tb.runCleanups()
	note := func(ctx context.Context, src string) h.Node {
		body, _, err := markdown.Nodes(ctx, []byte(src),
			markdown.WithHeadingLevel(2),
			markdown.WithImages(markdown.ImagesAsLinks))
		if err != nil {
			return h.P(h.T("This note cannot be shown."))
		}
		return h.Article(body)
	}
	dom := testkit.Mount(tb, func(ctx context.Context) h.Node {
		return note(ctx, "# Trip\n\nBring a <b>map</b>.\n\n![The hut](https://x.example/hut.jpg)")
	})
	fmt.Println(dom.QueryAll("h2")[0].Text())
	fmt.Println(dom.QueryAll("p")[0].Text())
	fmt.Println(len(dom.QueryAll("img")), dom.QueryAll("p")[1].Text())
	// Output:
	// Trip
	// Bring a <b>map</b>.
	// 0 The hut
}

// An answer is shown while it streams in. The paragraph keeps its element when
// the list below it grows.
func ExampleLive() {
	tb := &exampleTB{}
	defer tb.runCleanups()
	answer := rx.New("")
	dom := testkit.Mount(tb, func(ctx context.Context) h.Node {
		return h.Section(markdown.Live(ctx, answer.Get, markdown.WithIDPrefix("answer-1-")))
	})
	for _, piece := range []string{"You need:\n\n- fl", "our\n- wa", "ter"} {
		answer.Update(func(s string) string { return s + piece })
		dom.Flush()
		fmt.Println(len(dom.QueryAll("p")), len(dom.QueryAll("li")), dom.Text())
	}
	// Output:
	// 1 1 You need:fl
	// 1 2 You need:flourwa
	// 1 2 You need:flourwater
}
