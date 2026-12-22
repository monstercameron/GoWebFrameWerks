package device

import "context"

// PrintOptions configures PrintWithOptions.
type PrintOptions struct {
	// Title replaces document.title while the page prints. Browsers print it in
	// the page header and offer it as the file name of a saved PDF. The page's
	// own title is put back when PrintWithOptions returns. Empty keeps the
	// page's title.
	Title string
}

// Print opens the browser's print window for the page. It is PrintWithOptions
// with no options.
func Print(ctx context.Context) error {
	return PrintWithOptions(ctx, PrintOptions{})
}
