package router

import (
	"slices"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// stickyQuery is the set of query parameters a Mux keeps across in-app
// navigations. It lives in muxConfig, so it is fixed when New runs and shared by
// every Prefix and Layout group of the mux.
type stickyQuery struct {
	keys     []string // exact parameter names
	prefixes []string // names written as "prefix*", stored without the star
}

// StickyQuery is a MuxOption that keeps the named query parameters across
// in-app navigations. A name ending in "*" matches every parameter that starts
// with the part before the star, so StickyQuery("utm_*", "mode") keeps utm_source,
// utm_medium and mode. Repeated parameters are kept in their order. Only a
// trailing "*" is a wildcard; any other name, including a lone "*", is an exact
// name. Several StickyQuery options add up.
//
// When the current URL has a sticky parameter and the target does not set it,
// the parameter is added to the target. The target's own value always wins.
// The rule applies to the href that Link and LinkWith render (so server markup
// and the client agree and the href follows the query), to Navigate, Go,
// SetQuery and Replace, and to local guard redirects. It never applies to
// external URLs, other schemes, hash-only links, or history entries, which go
// back to the URL the browser recorded. WithoutStickyQuery and
// LinkOptions.NoStickyQuery opt out of a single navigation or link.
//
// The SSR route cache keys on the full request query, so a page rendered with
// one set of sticky parameters is never served for another.
func StickyQuery(keys ...string) MuxOption {
	return muxOptionFn(func(c *muxConfig) {
		for _, k := range keys {
			switch {
			case k == "":
			case len(k) > 1 && strings.HasSuffix(k, "*"):
				c.sticky.prefixes = append(c.sticky.prefixes, k[:len(k)-1])
			default:
				c.sticky.keys = append(c.sticky.keys, k)
			}
		}
	})
}

// WithoutStickyQuery is a NavOption that stops the navigation from adding the
// mux's sticky query parameters to its target. The target is used as given.
func WithoutStickyQuery() NavOption {
	return navOptionFn(func(c *navConfig) { c.noSticky = true })
}

// sticky returns the mux's sticky query set, or nil when there is none.
func (m *Mux) sticky() *stickyQuery {
	if m == nil || m.root == nil || m.root.cfg.sticky.empty() {
		return nil
	}
	return &m.root.cfg.sticky
}

// empty reports whether no parameter is sticky. It is safe on a nil receiver.
func (s *stickyQuery) empty() bool {
	return s == nil || len(s.keys) == 0 && len(s.prefixes) == 0
}

// match reports whether the decoded parameter name k is sticky.
func (s *stickyQuery) match(k string) bool {
	for _, e := range s.keys {
		if e == k {
			return true
		}
	}
	for _, p := range s.prefixes {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

// stickyTarget reports whether to can take sticky parameters: an in-app path or
// query, not an external URL, another scheme, or a hash-only link.
func stickyTarget(to string) bool {
	trimmed := strings.TrimLeftFunc(to, func(r rune) bool { return r <= 0x20 })
	if strings.HasPrefix(trimmed, "#") {
		return false
	}
	return !isExternalHref(to)
}

// apply returns to with the sticky parameters of rawQuery added, the ones
// that to does not set. rawQuery is the current URL's query string. The result
// keeps to's own query first, then the added pairs sorted by key (repeated
// values keep their order), encoded the same way as setQueryParam, and keeps
// to's fragment. Sorting by key means the server and the client write the same
// href for the same parameters, whatever order the request listed them in.
func (s *stickyQuery) apply(rawQuery, to string) string {
	if s.empty() || rawQuery == "" || !stickyTarget(to) {
		return to
	}
	path, targetQuery, hash := parseRawURL(to)
	set := parseQuery(targetQuery)

	type pair struct{ k, v string }
	var add []pair
	rem := rawQuery
	for len(rem) > 0 {
		part := rem
		if i := strings.IndexByte(rem, '&'); i >= 0 {
			part = rem[:i]
			rem = rem[i+1:]
		} else {
			rem = ""
		}
		if part == "" {
			continue
		}
		rawKey, rawVal := part, ""
		if eq := strings.IndexByte(part, '='); eq >= 0 {
			rawKey = part[:eq]
			rawVal = part[eq+1:]
		}
		k := queryUnescape(rawKey)
		if !s.match(k) {
			continue
		}
		if _, ok := set[k]; ok {
			continue
		}
		add = append(add, pair{k: k, v: queryUnescape(rawVal)})
	}
	if len(add) == 0 {
		return to
	}
	slices.SortStableFunc(add, func(a, b pair) int { return strings.Compare(a.k, b.k) })

	var b strings.Builder
	b.WriteString(targetQuery)
	for _, p := range add {
		if b.Len() > 0 {
			b.WriteByte('&')
		}
		b.WriteString(queryEscape(p.k))
		b.WriteByte('=')
		b.WriteString(queryEscape(p.v))
	}
	return formatURL(path, b.String(), hash)
}

// stickyLinkHref returns the href a Link renders for the current location.
// The sticky set is applied, then linkHref adds the hash-mode prefix.
func stickyLinkHref(rc *Context, s *stickyQuery, rawQuery, href string) string {
	return linkHref(rc, s.apply(rawQuery, href), false)
}

// stickyBound is the bound href of a Link under a sticky mux. It reads the
// whole location, so it follows every query change.
func stickyBound(rc *Context, s *stickyQuery, href string) rx.Getter[string] {
	return func(t *rx.Track) string {
		return stickyLinkHref(rc, s, rc.Location(t).RawQuery, href)
	}
}
