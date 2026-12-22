//go:build !js || !wasm

package markdown

import (
	"errors"

	"github.com/monstercameron/GoWebFrameWerks/content"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// Page is one document loaded by Loader: its typed frontmatter, its rendered
// HTML and its metadata.
type Page[T any] struct {
	Data T
	HTML sanitize.SafeHTML
	Meta Meta
}

// Loader returns a content.Loader for content.LoadCollection. It splits the
// YAML-subset frontmatter with content.ParseFrontmatter, decodes it with
// decode, and renders the body with Render, passing opts to Render. The
// Entry's Body is the Markdown source.
//
//	posts, err := content.LoadCollection(fsys, "posts",
//		markdown.Loader(func(fm map[string]any) (Post, error) { ... }),
//		nil)
//	// e, ok := posts.Get("hello"); e.Data.HTML is the sanitized body.
func Loader[T any](decode func(frontmatter map[string]any) (T, error), opts ...Option) content.Loader[Page[T]] {
	return func(_ string, raw []byte) (Page[T], string, error) {
		var zero Page[T]
		if decode == nil {
			return zero, "", errors.New("markdown: nil frontmatter decoder")
		}
		fields, body, err := content.ParseFrontmatter(string(raw))
		if err != nil {
			return zero, "", err
		}
		data, err := decode(fields)
		if err != nil {
			return zero, "", err
		}
		html, meta, err := Render([]byte(body), opts...)
		if err != nil {
			return zero, "", err
		}
		return Page[T]{Data: data, HTML: html, Meta: meta}, body, nil
	}
}
