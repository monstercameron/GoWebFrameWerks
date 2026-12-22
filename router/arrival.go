package router

// Arrival says how the user reached a page. See Context.Arrival.
type Arrival int

const (
	// ArrivedFirst is the first page of a full load: a typed address, a link
	// from another site, or a new tab.
	ArrivedFirst Arrival = iota
	// ArrivedByLink is a navigation inside the app that adds or replaces a
	// history entry: a link or Navigate.
	ArrivedByLink
	// ArrivedByHistory is Back, Forward or History.go, also when it needed a
	// full load.
	ArrivedByHistory
	// ArrivedByReload is a refresh of the page.
	ArrivedByReload
)

// String returns "first", "link", "history" or "reload".
func (a Arrival) String() string {
	switch a {
	case ArrivedByLink:
		return "link"
	case ArrivedByHistory:
		return "history"
	case ArrivedByReload:
		return "reload"
	}
	return "first"
}

// Arrival reports how the user reached the page that is mounted now, so that a
// page can, for example, play its opening animation once and stand still on
// Back, Forward and after a refresh. In a page function or a loader it is about
// the page being built. A guard that asks gets the answer for the navigation it
// guards.
//
// A change of only the query or the fragment keeps the page, and its Arrival. A
// kept-alive page that is shown again gets a new one. Arrival is not reactive.
//
// The server cannot tell and always answers ArrivedFirst. Use it for motion,
// focus and measurements, not for content, which would differ on hydration.
func (c *Context) Arrival() Arrival {
	if c == nil {
		return ArrivedFirst
	}
	if c.live != nil && c.committed.Load() {
		c = c.live
	}
	if a := c.arrival.Load(); a != 0 {
		return Arrival(a - 1)
	}
	if c.live != nil {
		return c.live.Arrival()
	}
	return loadArrival()
}

// setArrival records how the page of c was reached.
func (c *Context) setArrival(a Arrival) {
	if c != nil {
		c.arrival.Store(int32(a) + 1)
	}
}

func (cfg navConfig) arrival() Arrival {
	if cfg.fromHistory {
		return ArrivedByHistory
	}
	return ArrivedByLink
}

// arrivalKey carries the Arrival of a navigation to the request scopes that
// Resolve makes for it.
type arrivalKey struct{}
