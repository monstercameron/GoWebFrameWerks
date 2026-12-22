package app

import "sync"

// externalCSSPrefix is the URL directory the external stylesheet is served from.
// It is shared with the other /_fw/assets/ files, so the same cache and
// isolation headers apply.
const externalCSSPrefix = "/_fw/assets/"

// cssExternal is the state of WithExternalCSS and WithExternalCSSAbove. A nil
// *cssExternal keeps the default inline output.
type cssExternal struct {
	minBytes int
	once     sync.Once
	sheet    *externalSheet
}

// externalSheet is the global and token stylesheet moved out of the inline
// <style>. Its name is derived from its bytes, so a changed rule gets a new
// URL and the old one can be cached forever.
type externalSheet struct {
	name string // app.<16 hex digits>.css
	body string // LayerPrelude followed by the escaped global rules

	gzOnce sync.Once
	gz     []byte // gzip of body, built by the native server on first request
}

// WithExternalCSS moves the global and token CSS (css.Reset, css.RootVars,
// css.Theme, css.Global and the other GlobalRule values passed to WithGlobalCSS)
// out of the inline <style> into a content-hashed stylesheet at
// /_fw/assets/app.<hash>.css. The sheet is served with an immutable cache
// header and gzip precompression, and the page links it with a render-blocking
// <link rel="stylesheet">, so it never paints unstyled. Component CSS stays
// inline. The default output is inline, so apps opt in with this option.
func WithExternalCSS() Option {
	return WithExternalCSSAbove(0)
}

// WithExternalCSSAbove is WithExternalCSS with a size threshold: the global CSS
// moves to the external sheet only when its raw size is at least minBytes, and
// stays inline below it, where the extra request would cost more than it saves.
// minBytes <= 0 always uses the external sheet.
func WithExternalCSSAbove(minBytes int) Option {
	return optionFunc(func(a *App) {
		a.cssExt = &cssExternal{minBytes: minBytes}
	})
}
