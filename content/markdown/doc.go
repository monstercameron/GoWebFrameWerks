// Package markdown renders a documented subset of CommonMark and GitHub Flavored
// Markdown, with heading IDs, a table of contents, safe links, lazy images,
// language classes on fenced code, an excerpt and a reading time.
//
// One parser serves three ways to show a document:
//
//   - Render returns sanitized HTML, for pages that a server writes.
//   - Nodes returns elements, in the browser and on the server, for text that
//     arrives at run time.
//   - Live returns elements that follow a reactive source, for text that streams
//     in or is edited while it is shown. Unchanged blocks keep their elements.
//
// Loader and Page connect Render to content.LoadCollection. They exist only in
// native builds, because package content does not belong in a client bundle.
// Everything else builds for js/wasm too. The package uses the standard library
// only, and an app that does not import it pays no bytes for it.
//
// The supported syntax is listed in the documentation of Render.
package markdown
