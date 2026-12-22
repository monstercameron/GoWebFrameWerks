package router

import (
	"context"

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
}

// Link renders an <a> element that automatically sets aria-current="page"
// when active and intercepts local left-clicks (without Ctrl/Cmd/Shift/Alt,
// target="_blank", or download) to call rc.Navigate(href).
func Link(href string, items ...h.Item) h.Node {
	return LinkWith(href, LinkOptions{}, items...)
}

// LinkWith is Link with active-state options: an extra class while the link is
// current, and prefix matching so a section link stays current on its
// sub-pages. Both options apply only to in-app links.
func LinkWith(href string, opts LinkOptions, items ...h.Item) h.Node {
	var hasBlankTarget, hasDownload bool
	scanLinkAttrs(items, &hasBlankTarget, &hasDownload)
	targetPath, _, _ := parseRawURL(href)
	external := isExternalHref(href)
	exact := !opts.MatchPrefix

	return &view.CondNode{
		When: func(view.TrackToken) bool { return true },
		Then: func(ctx context.Context) view.Node {
			rc := From(ctx)
			aItems := make([]h.Item, 0, len(items)+4)
			var sticky *stickyQuery
			if rc != nil && !external && !opts.NoStickyQuery {
				sticky = rc.mux.sticky()
			}
			if sticky != nil {
				aItems = append(aItems, h.BindAttr("href", stickyBound(rc, sticky, href)))
			} else {
				aItems = append(aItems, h.Href(linkHref(rc, href, external)))
			}
			if rc != nil && !external {
				active := func(t *rx.Track) bool {
					return isPathActive(rc.Path(t), targetPath, exact)
				}
				aItems = append(aItems, h.BindAttr("aria-current", func(t *rx.Track) string {
					if active(t) {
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
							return active(tr)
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
							rc.Navigate(href)
						})
					}))
				}
			}
			aItems = append(aItems, items...)
			return h.A(aItems...)
		},
	}
}
