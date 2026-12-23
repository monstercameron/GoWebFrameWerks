//go:build !js || !wasm

package markdown

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/monstercameron/GoWebFrameWerks/content"
)

func TestLoaderWithLoadCollection(t *testing.T) {
	fsys := fstest.MapFS{
		"posts/hello.md": {Data: []byte("---\ntitle: Hello\n---\n# Intro\n\nA *short* post with words.\n")},
		"posts/bye.md":   {Data: []byte("---\ntitle: Bye\n---\nGoodbye.\n")},
	}
	type post struct{ Title string }
	type page = Page[post]
	decode := func(fm map[string]any) (post, error) {
		title, _ := fm["title"].(string)
		if title == "" {
			return post{}, errors.New("missing title")
		}
		return post{Title: title}, nil
	}
	coll, err := content.LoadCollection(fsys, "posts", Loader(decode), nil)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := coll.Get("hello")
	if !ok {
		t.Fatal("hello not loaded")
	}
	var p page = e.Data
	if p.Data.Title != "Hello" {
		t.Fatalf("title %q", p.Data.Title)
	}
	if !strings.Contains(p.HTML.String(), "<em>short</em>") {
		t.Fatalf("html %q", p.HTML.String())
	}
	if len(p.Meta.TOC) != 1 || p.Meta.TOC[0].ID != "intro" {
		t.Fatalf("toc %+v", p.Meta.TOC)
	}
	if e.Body != "# Intro\n\nA *short* post with words.\n" {
		t.Fatalf("entry body %q", e.Body)
	}
}

func TestLoaderPropagatesDecodeError(t *testing.T) {
	fsys := fstest.MapFS{"posts/x.md": {Data: []byte("body only\n")}}
	_, err := content.LoadCollection(fsys, "posts", Loader(func(map[string]any) (int, error) {
		return 0, errors.New("bad frontmatter")
	}), nil)
	if err == nil || !strings.Contains(err.Error(), "bad frontmatter") {
		t.Fatalf("got err %v", err)
	}
}

func TestLoaderNilDecoder(t *testing.T) {
	_, _, err := Loader[int](nil)("x.md", []byte("body"))
	if err == nil {
		t.Fatal("nil decoder accepted")
	}
}
