// Package markdown renders a documented subset of CommonMark and GitHub Flavored
// Markdown to sanitized HTML, with heading IDs, a table of contents, safe links,
// lazy images, language classes on fenced code, an excerpt and a reading time.
//
// The package is server-only. Every file except this one is built only when
// the target is not js/wasm, so it never adds bytes to a client bundle. It is
// stdlib-only and depends on sanitize and content.
//
// The supported syntax is listed in the package's Render documentation.
package markdown
