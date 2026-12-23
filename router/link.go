package router

import (
	"context"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// LinkOptions configures LinkWith. The zero value gives the behaviour of Link.
type LinkOptions struct {
	// ActiveClass is added to the anchor while the link is current. Empty adds
	// no class. The class must already be defined by the application's styles.
	ActiveClass string
	// MatchPrefix makes the link current on the paths below its href as well as
	// on the href itself, so a section link such as /settings stays current on
	// /settings/profile. Without it only the exact path is current.
	MatchPrefix bool
	// NoStickyQuery leaves the href as written, without the query parameters
	// that StickyQuery keeps across navigations.
	NoStickyQuery bool
	// MergeQuery keeps the current query parameters and lays those of the href over
	// them, as WithMergeQuery does for Navigate.
	MergeQuery bool
}

// Link renders an <a> element that automatically sets aria-current="page"
// when active and intercepts local left-clicks (without Ctrl/Cmd/Shift/Alt,
// target="_blank", or download) to call rc.Navigate(href).
//
// An href without a path is relative to the current address, as Navigate
// describes, and the rendered attribute follows that address: "?open=7" on
// /budgets renders /budgets?open=7. Such a link is on every page it is shown on,
// so it always has aria-current, like the same link written with its path.
func Link(href string, items ...h.Item) h.Node {
	return LinkWith(href, LinkOptions{}, items...)
}

// LinkWith is Link with active-state options: an extra class while the link is
// current, and prefix matching so a section link stays current on its
// sub-pages. Both options apply only to in-app links.
func LinkWith(href string, opts LinkOptions, items ...h.Item) h.Node {
	var hasBlankTarget, hasDownload bool
	scanLinkAttrs(items, &hasBlankTarget, &hasDownload)
	external := isExternalHref(href)
	active := activeMatch(href, !opts.MatchPrefix)

	return &view.CondNode{
		When: func(view.TrackToken) bool { return true },
		Then: func(ctx context.Context) view.Node {
			rc := From(ctx)
			aItems := make([]h.Item, 0, len(items)+4)
			switch {
			case rc == nil || external:
				aItems = append(aItems, h.Href(href))
			case linkFollowsLocation(rc.mux, href, opts):
				aItems = append(aItems, h.BindAttr("href", func(t *rx.Track) string {
					return rc.mux.linkHref(rc.Location(t), href, opts)
				}))
			case rc.mux.HashMode():
				aItems = append(aItems, h.Href(rc.mux.linkHref(Location{}, href, opts)))
			default:
				aItems = append(aItems, h.Href(href))
			}
			if rc != nil && !external {
				aItems = append(aItems, h.BindAttr("aria-current", func(t *rx.Track) string {
					if active(rc, t) {
						return "page"
					}
					return ""
				}))
				if opts.ActiveClass != "" {
					aItems = append(aItems, view.DynamicStyleItem{
						ClassName: opts.ActiveClass,
						When: func(tok view.TrackToken) bool {
							tr, _ := tok.(*rx.Track)
							if tr == nil {
								tr = rx.Untracked()
							}
							return active(rc, tr)
						},
					})
				}
				if !hasBlankTarget && !hasDownload {
					aItems = append(aItems, h.On("click", func(ev h.Event) {
						if ev.DefaultPrevented() || ev.CtrlKey() || ev.MetaKey() || ev.ShiftKey() || ev.AltKey() || ev.Button() != 0 {
							return
						}
						ev.PreventDefault()
						dispatchNav(func() {
							rc.navigateLink(href, opts)
						})
					}))
				}
			}
			aItems = append(aItems, items...)
			return h.A(aItems...)
		},
	}
}

// linkFollowsLocation reports whether the href attribute of an in-app link
// depends on the current address. "#fragment" alone does not outside hash mode:
// the browser resolves it against the address bar, where the location already is.
func linkFollowsLocation(m *Mux, href string, opts LinkOptions) bool {
	rel, pathless := pathlessTarget(href)
	if strings.HasPrefix(rel, "#") {
		return m.HashMode()
	}
	return pathless || opts.MergeQuery || !opts.NoStickyQuery && m.sticky() != nil
}

// navigateLink follows a link that was clicked, to the address its href shows.
func (c *Context) navigateLink(href string, opts LinkOptions) {
	var nav []NavOption
	if opts.MergeQuery {
		nav = append(nav, WithMergeQuery())
	}
	if opts.NoStickyQuery {
		nav = append(nav, WithoutStickyQuery())
	}
	c.Navigate(href, nav...)
}
