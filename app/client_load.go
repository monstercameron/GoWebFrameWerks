package app

// ClientLoad chooses when the browser starts downloading the Wasm bundle on an
// SSR page. Pick one value; the zero value is LoadEager.
type ClientLoad uint8

const (
	// LoadEager starts the download with the document. The preload is emitted
	// with fetchpriority="low", so it yields to the fonts and images that the
	// server-rendered page needs first.
	LoadEager ClientLoad = iota
	// LoadAfterPaint starts the download after the load event and two animation
	// frames. No preload is emitted, so the download waits for the loader.
	LoadAfterPaint
	// LoadIdle starts the download once the browser is idle after load, or after
	// 2s at most. No preload is emitted.
	LoadIdle
)

// String returns the value of the fw-load meta tag for m.
func (m ClientLoad) String() string {
	switch m {
	case LoadAfterPaint:
		return "after-paint"
	case LoadIdle:
		return "idle"
	default:
		return "eager"
	}
}

// WithClientLoad sets when the client downloads the Wasm bundle on SSR pages.
// The loader starts a deferred download early when the user presses a key,
// touches or clicks before the start point, so interaction is never delayed by
// the schedule. It does not change CSR-only pages, which have no server
// document to show first.
//
// The default (LoadEager) keeps interactivity as soon as possible and lowers
// the download's priority. Use LoadAfterPaint or LoadIdle when the server
// document is fully usable without JavaScript and first paint must not
// compete with the bundle, at the cost of a later start for controls that need
// Wasm and no interaction before then.
func WithClientLoad(mode ClientLoad) Option {
	return optionFunc(func(a *App) { a.clientLoad = mode })
}

// clientLoadMode returns the configured mode, or LoadEager for a nil App.
func (a *App) clientLoadMode() ClientLoad {
	if a == nil {
		return LoadEager
	}
	return a.clientLoad
}
