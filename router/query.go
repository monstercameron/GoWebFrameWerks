package router

import (
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// PeekQuery returns the first value for query parameter k (untracked).
func (c *Context) PeekQuery(k string) string {
	if c == nil || k == "" {
		return ""
	}
	if c.live != nil && c.committed.Load() {
		return c.live.PeekQuery(k)
	}
	vals := parseQuery(c.locSig.Peek().RawQuery)
	if len(vals[k]) == 0 {
		return ""
	}
	return vals[k][0]
}

// queryRead returns a reactive read-only signal for the first value of query parameter k.
func (c *Context) queryRead(k string) rx.Read[string] {
	c = c.target()
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.querySignals == nil {
		c.querySignals = make(map[string]*rx.Signal[string])
	}
	c.syncSignals = syncLocationSignals
	if sig, ok := c.querySignals[k]; ok {
		return sig
	}
	vals := parseQuery(c.locSig.Peek().RawQuery)
	var cur string
	if len(vals[k]) > 0 {
		cur = vals[k][0]
	}
	sig := rx.New(cur)
	c.querySignals[k] = sig
	return sig
}

// Query returns the first value of query parameter k.
func (c *Context) Query(t *rx.Track, k string) string {
	r := c.queryRead(k)
	if r == nil {
		return ""
	}
	return r.Get(t)
}

// queryAllRead returns a reactive read-only signal for all values of query parameter k.
func (c *Context) queryAllRead(k string) rx.Read[[]string] {
	c = c.target()
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.queryAllSignals == nil {
		c.queryAllSignals = make(map[string]*rx.Signal[[]string])
	}
	c.syncSignals = syncLocationSignals
	if sig, ok := c.queryAllSignals[k]; ok {
		return sig
	}
	vals := parseQuery(c.locSig.Peek().RawQuery)
	cur := copyStrings(vals[k])
	sig := rx.NewEqual(cur, stringsEqual)
	c.queryAllSignals[k] = sig
	return sig
}

// QueryAll returns all values of query parameter k.
func (c *Context) QueryAll(t *rx.Track, k string) []string {
	r := c.queryAllRead(k)
	if r == nil {
		return nil
	}
	return r.Get(t)
}

// SetQuery updates query parameter k to v (or removes k when v == "") and navigates
// to the resulting URL.
func (c *Context) SetQuery(k, v string, opts ...NavOption) {
	c = c.target()
	if c == nil || k == "" {
		return
	}
	cur := c.locSig.Peek()
	nextQuery := setQueryParam(cur.RawQuery, k, v)
	target := formatURL(cur.Path, nextQuery, cur.Hash)
	c.Navigate(target, opts...)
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
