//go:build !js || !wasm

package markdown_test

import (
	"fmt"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/content"
	"github.com/monstercameron/GoWebFrameWerks/content/markdown"
)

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
