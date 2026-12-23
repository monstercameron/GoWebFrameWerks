package router

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// WithMergeQuery is a NavOption that keeps the query parameters of the current
// address and lays those of the target over them, so that Navigate("?open=7",
// WithMergeQuery()) opens a record and leaves the filters of a list alone. A
// parameter the target names replaces every current value of that name, and one it
// gives as "name=" is removed. A target with a path keeps the parameters too.
//
// Without it the query of the target replaces the current one, as in a browser.
// LinkOptions.MergeQuery is the same for a link.
func WithMergeQuery() NavOption {
	return navOptionFn(func(c *navConfig) { c.mergeQuery = true })
}

// pathlessTarget reports whether to names no path: it is empty or starts with "?"
// or "#". It returns to without the leading spaces and control characters that a
// browser ignores.
func pathlessTarget(to string) (string, bool) {
	rel := strings.TrimLeftFunc(to, func(r rune) bool { return r <= 0x20 })
	return rel, rel == "" || rel[0] == '?' || rel[0] == '#'
}

// completeTarget returns to with the path it leaves out, and with the query too if
// it leaves out both, taken from cur as a browser takes them from the address of
// the document. A target with a path is returned as it is.
func completeTarget(cur Location, to string) string {
	rel, ok := pathlessTarget(to)
	if !ok {
		return to
	}
	if strings.HasPrefix(rel, "?") {
		query, hash, _ := strings.Cut(rel[1:], "#")
		return formatURL(cur.Path, query, hash)
	}
	return formatURL(cur.Path, cur.RawQuery, strings.TrimPrefix(rel, "#"))
}

// resolveTarget returns the address that a navigation from cur to to leads to:
// completed, with the current query merged in if merge is set, and with the
// sticky parameters of m unless noSticky is set.
func (m *Mux) resolveTarget(cur Location, to string, merge, noSticky bool) string {
	rel, pathless := pathlessTarget(to)
	to = completeTarget(cur, to)
	// "" and "#fragment" have the current query already.
	if merge && (!pathless || strings.HasPrefix(rel, "?")) {
		to = mergeQuery(cur.RawQuery, to)
	}
	if noSticky {
		return to
	}
	return m.sticky().apply(cur.RawQuery, to)
}

// mergeQuery returns to with the parameters of rawQuery that it does not name in
// front of its own, and without the ones it names with an empty value.
func mergeQuery(rawQuery, to string) string {
	if isExternalHref(to) {
		return to
	}
	path, own, hash := parseRawURL(to)
	named := parseQuery(own)
	var kept []string
	for part := range strings.SplitSeq(rawQuery, "&") {
		name, _, _ := strings.Cut(part, "=")
		if _, ok := named[queryUnescape(name)]; part != "" && !ok {
			kept = append(kept, part)
		}
	}
	for part := range strings.SplitSeq(own, "&") {
		if _, val, hasVal := strings.Cut(part, "="); part != "" && (val != "" || !hasVal) {
			kept = append(kept, part)
		}
	}
	return formatURL(path, strings.Join(kept, "&"), hash)
}

// here returns the location that a target without a path is relative to: that of
// the page being built when c is its request scope, the current one otherwise.
func (c *Context) here() Location {
	return c.reader(rx.Untracked()).locSig.Peek()
}
