package router

import (
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// PeekQuery returns the first value for query parameter k (untracked).
func (c *Context) PeekQuery(k string) string {
	c = c.reader(rx.Untracked())
	if c == nil || k == "" {
		return ""
	}
	return firstQueryValue(c.locSig.Peek().RawQuery, k)
}

// querySignal returns the signal that wakes the readers of the first value of
// query parameter k.
func (c *Context) querySignal(k string) *rx.Signal[string] {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.querySignals == nil {
		c.querySignals = make(map[string]*rx.Signal[string])
	}
	c.syncSignals = syncLocationSignals
	if sig, ok := c.querySignals[k]; ok {
		return sig
	}
	sig := rx.New(firstQueryValue(c.locSig.Peek().RawQuery, k))
	c.querySignals[k] = sig
	return sig
}

// Query returns the first value of query parameter k.
func (c *Context) Query(t *rx.Track, k string) string {
	c = c.reader(t)
	if c == nil {
		return ""
	}
	_ = c.querySignal(k).Get(t)
	return firstQueryValue(c.locSig.Peek().RawQuery, k)
}

// queryAllSignal returns the signal that wakes the readers of all values of query
// parameter k.
func (c *Context) queryAllSignal(k string) *rx.Signal[[]string] {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.queryAllSignals == nil {
		c.queryAllSignals = make(map[string]*rx.Signal[[]string])
	}
	c.syncSignals = syncLocationSignals
	if sig, ok := c.queryAllSignals[k]; ok {
		return sig
	}
	sig := rx.NewEqual(queryValues(c.locSig.Peek().RawQuery, k), stringsEqual)
	c.queryAllSignals[k] = sig
	return sig
}

// QueryAll returns all values of query parameter k.
func (c *Context) QueryAll(t *rx.Track, k string) []string {
	c = c.reader(t)
	if c == nil {
		return nil
	}
	_ = c.queryAllSignal(k).Get(t)
	return queryValues(c.locSig.Peek().RawQuery, k)
}

// SetQuery updates query parameter k to v (or removes k when v == "") and navigates
// to the resulting URL. It changes something on the page that is being read, so it
// keeps the scroll position; pass WithScroll(true) to scroll as Navigate to another
// page does.
//
// Called while the page is being built, it takes effect once the page is on
// screen, as described at Navigate.
func (c *Context) SetQuery(k, v string, opts ...NavOption) {
	if c == nil || k == "" {
		return
	}
	cur := c.here()
	if c.holdNavigation(cur.Path, func() { c.SetQuery(k, v, opts...) }) {
		return
	}
	nextQuery := setQueryParam(cur.RawQuery, k, v)
	target := formatURL(cur.Path, nextQuery, cur.Hash)
	// The options of the caller come last, so that WithScroll(true) wins.
	c.Navigate(target, append([]NavOption{WithScroll(false)}, opts...)...)
}

// SetQueries applies all key/value updates atomically in a single navigation
// (empty string removes a key, empty keys are ignored). It keeps the scroll
// position by default (pass WithScroll(true) to scroll) and skips navigating
// when the resulting query string is unchanged.
//
// Called while the page is being built, it takes effect once the page is on
// screen, as described at Navigate.
func (c *Context) SetQueries(updates map[string]string, opts ...NavOption) {
	if c == nil || len(updates) == 0 {
		return
	}
	cur := c.here()
	if c.holdNavigation(cur.Path, func() {
		snap := make(map[string]string, len(updates))
		for k, v := range updates {
			snap[k] = v
		}
		c.SetQueries(snap, opts...)
	}) {
		return
	}
	nextQuery := setQueryParams(cur.RawQuery, updates)
	if nextQuery == cur.RawQuery {
		return
	}
	target := formatURL(cur.Path, nextQuery, cur.Hash)
	c.Navigate(target, append([]NavOption{WithScroll(false)}, opts...)...)
}

func copyStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func stringsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
