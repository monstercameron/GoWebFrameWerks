package restaurant

import (
	"context"
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/menu"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"

	"github.com/monstercameron/GoWebFrameWidgets/kit"
)

var (
	photoGrid = css.Style(css.Decls("display: grid; grid-template-columns: repeat(auto-fill, minmax(190px, 1fr)); gap: var(--s3)"))
	photoCard = css.Style(css.Decls("display: flex; flex-direction: column; gap: var(--s2); padding: var(--s3); border: 2px dashed var(--line-strong); border-radius: var(--r3); background: var(--surface); transition: border-color 140ms ease-out, background-color 140ms ease-out"), css.Media(reducedQuery, css.Decls("transition: none")))
	photoHot  = css.Style(css.Decls("border-color: var(--accent); background: var(--accent-tint)"))
	photoName = css.Style(css.Decls("font-weight: 800; font-size: 14px"))
	photoClip = css.Style(css.Decls("overflow: hidden"))
	photoPick = css.Style(tintOnHover, css.Decls("display: inline-flex; align-items: center; justify-content: center; min-height: 36px; padding: 0 var(--s3); border-radius: var(--r2); border: 1px solid var(--line-strong); background: var(--surface-2); font-weight: 700; font-size: 13px; cursor: pointer"),
		css.FocusWithin(css.Decls("outline: 3px solid var(--accent); outline-offset: 2px")))
	photoMsg = css.Style(css.Decls("font-size: 12.5px; font-weight: 600; min-height: 18px; color: var(--ink-2)"))
	photoErr = css.Style(css.Decls("color: var(--danger)"))
	photoImg = css.Style(css.Decls("display: block; object-fit: cover"))
	artBig   = css.Style(css.Decls("width: 96px; height: 96px"))
	tileBig  = css.Style(css.Decls("width: 96px; height: 96px"))
)

// dishPhoto is a dish's custom photo: a preview URL of the dropped file, and
// the owner that revokes it when the photo is replaced or removed.
type dishPhoto struct {
	URL   h.PreviewURL
	Name  string
	Rev   uint64 // set by Store.SetPhoto, so a redraw can tell one photo from the next
	owner *rx.Owner
}

// newDishPhoto makes the preview URL of f under its own owner, a child scope of
// the store's context, so the URL outlives the Settings card that took the drop
// and is revoked when the photo goes away or the app does.
func newDishPhoto(ctx context.Context, f device.File) dishPhoto {
	pctx, owner := rx.NewRootContext(ctx)
	return dishPhoto{URL: f.PreviewURL(pctx), Name: f.Name, owner: owner}
}

// SetPhoto gives a dish a custom photo, replacing and revoking any earlier one.
func (s *Store) SetPhoto(id string, p dishPhoto) {
	s.photoRev++
	p.Rev = s.photoRev
	next := make(map[string]dishPhoto, len(s.Photos.Peek())+1)
	for k, v := range s.Photos.Peek() {
		next[k] = v
	}
	old, had := next[id]
	next[id] = p
	s.Photos.Set(next)
	if had && old.owner != nil {
		old.owner.Dispose()
	}
}

// ClearPhoto takes a dish's custom photo away and revokes its preview URL.
func (s *Store) ClearPhoto(id string) {
	next := make(map[string]dishPhoto, len(s.Photos.Peek()))
	for k, v := range s.Photos.Peek() {
		if k != id {
			next[k] = v
		}
	}
	old, had := s.Photos.Peek()[id]
	s.Photos.Set(next)
	if had && old.owner != nil {
		old.owner.Dispose()
	}
}

// photoKey changes whenever the picture of a dish does, so a keyed region
// redraws exactly then.
func (s *Store) photoKey(id string) func(*rx.Track) string {
	return func(t *rx.Track) string {
		if p, ok := s.Photos.Get(t)[id]; ok {
			return id + "#" + strconv.FormatUint(p.Rev, 10)
		}
		return id
	}
}

// photoArt shows a dish's photo on a tile, through the preview URL of the
// dropped file. It is decoration: the tile's parent names it.
func photoArt(p dishPhoto, size, tile cssSheet) h.Node {
	return h.Span(artTile, tile, photoClip, h.Aria("hidden", "true"),
		h.ImagePreview(p.URL, "", h.ImageSize(96, 96), h.ImageItems(photoImg, size)))
}

// dishPicture is a dish's art, or its custom photo once it has one.
func dishPicture(st *Store, it menu.Item, size, tile cssSheet) h.Node {
	return h.Key(st.photoKey(it.ID), func(context.Context, string) h.Node {
		if p, ok := st.Photos.Peek()[it.ID]; ok {
			return photoArt(p, size, tile)
		}
		return dishArt(it, size, tile)
	})
}

// photoSection is the Settings card of dishes that take a dropped photo. Each
// dish is a drop target and also has a file picker, so the interaction works
// without a pointer.
func photoSection(ctx context.Context, st *Store) h.Node {
	loc := i18n.Locale(ctx)
	cards := make([]h.Item, 0, len(st.Menu.Items)+1)
	cards = append(cards, photoGrid, h.TestID("photo-grid"))
	for _, it := range st.Menu.Items {
		cards = append(cards, photoCardFor(ctx, st, it, loc))
	}
	return h.Div(colFlex, h.P(muted, tr(ctx, "set.photos_help")), h.Div(cards...))
}

func photoCardFor(ctx context.Context, st *Store, it menu.Item, loc func(*rx.Track) string) h.Node {
	hot := rx.New(false)
	note := rx.New("") // a message key, shown under the card
	bad := rx.New(false)
	say := func(key string, isErr bool) { bad.Set(isErr); note.Set(key) }

	refuse := func(reason string) {
		say("set.photo_"+reason, true)
		a11y.Announce(ctx, i18n.T(ctx, "set.photo_"+reason), a11y.Assertive)
	}
	use := func(f device.File) {
		// File contents are read after the handler returns, off the event.
		app.Go(ctx, func(c context.Context) {
			data, rerr := f.Bytes(c)
			if rerr == nil {
				rerr = checkPhoto(data)
			}
			if rerr != nil {
				say("set.photo_unreadable", true)
				a11y.Announce(ctx, i18n.T(ctx, "set.photo_unreadable"), a11y.Assertive)
				return
			}
			st.SetPhoto(it.ID, newDishPhoto(st.ctx, f))
			say("set.photo_ok", false)
			a11y.Announce(ctx, i18n.T(ctx, "set.photo_ok", i18n.Str("dish", it.Name.In(st.Locale()))), a11y.Polite)
		})
	}
	return h.Div(photoCard, h.TestID("photo-card-"+it.ID), h.Role("group"),
		h.BindAttr("aria-label", func(t *rx.Track) string { return it.Name.In(loc(t)) }),
		css.When(hot.Get, photoHot),
		h.OnDragOver(func(h.Event) {}, h.Prevent()),
		h.OnDragEnter(func(h.Event) { hot.Set(true) }, h.Prevent()),
		h.OnDragLeave(func(h.Event) { hot.Set(false) }),
		h.OnDrop(func(ev h.Event) {
			hot.Set(false)
			files, err := device.FilesFromDropWith(ev, photoLimits)
			if f, reason := pickPhoto(files, err); reason != photoNone {
				refuse(reason)
			} else {
				use(f)
			}
		}, h.Prevent()),
		h.Div(rowFlex,
			h.Div(h.TestID("photo-preview-"+it.ID), h.Role("img"), h.BindAttr("aria-label", i18n.BindT(ctx, "set.photo_preview")),
				h.Key(st.photoKey(it.ID), func(context.Context, string) h.Node {
					if p, ok := st.Photos.Peek()[it.ID]; ok {
						return photoArt(p, artBig, tileBig)
					}
					return dishArt(it, artBig, tileBig)
				})),
			h.Div(h.Div(photoName, h.Text(func(t *rx.Track) string { return it.Name.In(loc(t)) })),
				h.Div(muted, h.If(hot.Get, func(context.Context) h.Node { return tr(ctx, "set.photo_drop") })))),
		h.Label(photoPick, h.TestID("photo-pick-"+it.ID), tr(ctx, "set.photo_choose"),
			h.Input(srOnly, h.Type("file"), h.Attr("accept", "image/png,image/jpeg,image/gif"), h.TestID("photo-file-"+it.ID), device.BindFiles(func(files []device.File) {
				if f, reason := pickInputFile(files); reason != photoNone {
					refuse(reason)
				} else {
					use(f)
				}
			}))),
		h.If(func(t *rx.Track) bool { _, ok := st.Photos.Get(t)[it.ID]; return ok }, func(context.Context) h.Node {
			return kit.Button(ctx, kit.ButtonOpts{Common: kit.Common{Size: kit.SizeSm, Attrs: testID("photo-reset-" + it.ID)}, Label: msg("set.photo_reset"), Variant: kit.Ghost,
				OnClick: func() { st.ClearPhoto(it.ID); say("", false) }})
		}),
		h.Div(photoMsg, css.When(bad.Get, photoErr), h.TestID("photo-msg-"+it.ID), h.Role("status"),
			h.Text(func(t *rx.Track) string {
				if k := note.Get(t); k != "" {
					return tt(ctx, t, k, i18n.Str("dish", it.Name.In(loc(t))))
				}
				return ""
			})))
}
