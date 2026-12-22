package app

import "context"

// WithStaticPaths lists paths for a build-time prerender (fw export --target
// static --ssr) that the router cannot enumerate: one concrete path, such as
// "/items/1", for each page of a dynamic route. Static routes need no entry.
// A listed path that answers 404 fails the export. The option may be given
// more than once, and paths runs on the server only, during an export.
func WithStaticPaths(paths func(ctx context.Context) ([]string, error)) Option {
	return optionFunc(func(a *App) { a.addStaticPaths(paths) })
}
