package restaurant

import (
	"context"
	"math"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// The floor's hands-on interactions: dragging a waiting party onto a table
// (the browser's drag and drop for a mouse, pointer events and a drag spring
// for touch and pen), a context menu on a table (right click, long press or
// the menu key), a double click to seat a walk-in, and arrow keys that move
// focus across the tiles with a roving tabindex. Every one of them has a
// keyboard route as well: the Seat button on a waiting party, Enter on a tile
// and Shift+F10 for the menu.

var (
	dropCan     = css.Style(css.Decls("outline: 2px dashed color-mix(in srgb, var(--ok) 75%, transparent); outline-offset: 2px"))
	dropHot     = css.Style(css.Decls("outline: 3px solid var(--ok); outline-offset: 2px; background: color-mix(in srgb, var(--ok) 24%, var(--surface))"))
	dropNo      = css.Style(css.Decls("outline: 3px solid var(--danger); outline-offset: 2px; background: color-mix(in srgb, var(--danger) 16%, var(--surface))"))
	landedSheet = css.Style(css.Decls("animation: rest-landed 700ms ease-out"), css.Media(reducedQuery, css.Decls("animation: none")))
	gripSheet   = css.Style(css.Decls("touch-action: none; cursor: grab; user-select: none"))
	dragRowPos  = css.Style(css.Decls("translate: var(--gx, 0px) var(--gy, 0px)"))
	dragRowUp   = css.Style(css.Decls("position: relative; z-index: 6; background: var(--surface); box-shadow: var(--shadow-2); border-radius: var(--r2); opacity: 0.96"))
	panelBase   = css.Style(css.Decls("border-radius: var(--r3); transition: box-shadow 160ms ease-out"), css.Media(reducedQuery, css.Decls("transition: none")))
	panelOn     = css.Style(css.Decls("box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 45%, transparent)"))
	ctxPop      = css.Style(css.Decls("position: fixed; left: min(var(--cx), calc(100vw - 232px)); top: min(var(--cy), calc(100vh - 270px)); z-index: 60; min-width: 216px; margin: 0; padding: 6px; list-style: none; background: var(--surface); color: var(--ink); border: 1px solid var(--line-strong); border-radius: var(--r2); box-shadow: var(--shadow-2)"))
	ctxItem     = css.Style(tintOnHover, css.Decls("display: flex; align-items: center; gap: var(--s2); min-height: 40px; padding: 0 var(--s3); border-radius: 8px; font-weight: 600; cursor: pointer; outline: none"),
		css.AttrSel(`[data-active="true"]`, css.Decls("background: var(--accent-tint); color: var(--accent)")),
		css.AttrSel(`[aria-disabled="true"]`, css.Decls("opacity: 0.45; cursor: default")))
	dropHint = css.Style(css.Decls("font-size: 12.5px; color: var(--ink-3); padding: var(--s2) var(--s4) var(--s3)"))
)

// shakeAnim is the no of a refused drop: the tile shakes sideways and settles.
var shakeAnim = anim.Transition{
	Enter: []anim.Keyframe{
		{"translate": "0px 0px"}, {"translate": "-9px 0px"}, {"translate": "8px 0px"},
		{"translate": "-5px 0px"}, {"translate": "3px 0px"}, {"translate": "0px 0px"},
	},
	Duration: 400 * time.Millisecond, Easing: easeOut,
}

// dragParty is the waitlist party being dragged. Wait is 0 when nothing is.
type dragParty struct {
	Wait, Size int
	Name       string
}

// pointerDrag tracks one touch or pen press on a party's grip.
type pointerDrag struct {
	active, moved bool
	id            int
	sx, sy        float64
}

// floorFX is the state behind the floor's interactions.
type floorFX struct {
	ctx context.Context
	st  *Store
	d   *floorDialogs

	party     *rx.Signal[dragParty]
	over      *rx.Signal[int]
	cur       *rx.Signal[int]
	panel     *rx.Signal[string]
	menuTable *rx.Signal[int]
	menu      *a11y.ContextMenu

	shakes map[int]*rx.Signal[int]
	landed map[int]*rx.Signal[bool]
	refs   map[int]*h.ElRef

	gen     atomic.Int64
	tapStop func()
}

func newFloorFX(ctx context.Context, st *Store, d *floorDialogs) *floorFX {
	fx := &floorFX{ctx: ctx, st: st, d: d,
		party: rx.New(dragParty{}), over: rx.New(0), cur: rx.New(0), panel: rx.New(""), menuTable: rx.New(0),
		shakes: map[int]*rx.Signal[int]{}, landed: map[int]*rx.Signal[bool]{}, refs: map[int]*h.ElRef{}}
	tbl := func(t *rx.Track) TableView { v, _ := st.Tables.Get(t, fx.menuTable.Get(t)); return v }
	idle := func(t *rx.Track) bool {
		s := tbl(t)
		return s.MergedInto != 0 || (s.Status != pos.Free && s.Status != pos.Reserved)
	}
	label := func(key string) func(*rx.Track) string { return i18n.BindT(ctx, key) }
	fx.menu = a11y.NewContextMenu(ctx, a11y.ContextMenuOptions{
		Items: []a11y.MenuItem{
			{ID: "ctx-seat", LabelFn: label("floor.ctx_seat"), DisabledFn: idle, OnSelect: func() { d.tap(fx.menuView()) }},
			{ID: "ctx-move", LabelFn: label("floor.move"), DisabledFn: func(t *rx.Track) bool { return !movable(tbl(t)) }, OnSelect: func() { d.openMoveFrom(fx.menuTable.Peek()) }},
			{ID: "ctx-merge", LabelFn: label("floor.ctx_merge"), DisabledFn: func(t *rx.Track) bool { return tbl(t).MergedInto != 0 }, OnSelect: func() { d.openMergeWith(fx.menuTable.Peek()) }},
			{ID: "ctx-clean", LabelFn: label("floor.ctx_clean"), DisabledFn: func(t *rx.Track) bool { return tbl(t).Status != pos.NeedsCleaning }, OnSelect: func() { d.tap(fx.menuView()) }},
			{ID: "ctx-bill", LabelFn: label("floor.ctx_bill"), DisabledFn: func(t *rx.Track) bool { return tbl(t).Order == 0 }, OnSelect: func() {
				st.Intent.Set("print")
				router.Go(ctx, "/tables/"+strconv.Itoa(fx.menuTable.Peek())+"/bill")
			}},
		},
		OnOpenChange: func(open bool) {
			if open {
				return
			}
			if ref := fx.refs[fx.menuTable.Peek()]; ref != nil {
				ref.Focus()
			}
		},
	})
	return fx
}

func (fx *floorFX) menuView() TableView {
	v, _ := fx.st.Tables.Peek(fx.menuTable.Peek())
	return v
}

func (fx *floorFX) shakeSig(id int) *rx.Signal[int] {
	if s, ok := fx.shakes[id]; ok {
		return s
	}
	s := rx.New(0)
	fx.shakes[id] = s
	return s
}

func (fx *floorFX) landedSig(id int) *rx.Signal[bool] {
	if s, ok := fx.landed[id]; ok {
		return s
	}
	s := rx.New(false)
	fx.landed[id] = s
	return s
}

// rects are the boxes of the tiles on the page now, in table order.
func (fx *floorFX) rects() []tileRect {
	out := make([]tileRect, 0, len(fx.refs))
	for id, ref := range fx.refs {
		if !ref.IsConnected() {
			continue
		}
		r := ref.BoundingRect()
		out = append(out, tileRect{ID: id, X: r.Left, Y: r.Top, W: r.Width, H: r.Height})
	}
	slices.SortFunc(out, func(a, b tileRect) int { return a.ID - b.ID })
	return out
}

func (fx *floorFX) say(key string, args ...i18n.Arg) {
	a11y.Announce(fx.ctx, i18n.T(fx.ctx, key, args...), a11y.Polite)
}

// ---- drag and drop ----

func (fx *floorFX) endDrag() {
	fx.gen.Add(1)
	fx.party.Set(dragParty{})
	fx.over.Set(0)
}

// enter marks a table as the one under the dragged party and says, to the eye
// through the highlight and to assistive technology through the live region,
// whether the party can sit there.
func (fx *floorFX) enter(id int) {
	fx.gen.Add(1)
	if fx.over.Peek() == id {
		return
	}
	fx.over.Set(id)
	p := fx.party.Peek()
	tb, ok := fx.st.Tables.Peek(id)
	if p.Wait == 0 || !ok {
		return
	}
	args := []i18n.Arg{i18n.Str("table", tb.Name), i18n.Str("party", p.Name), i18n.Int("seats", tb.Seats)}
	switch seatCheck(tb, p.Size) {
	case seatOK:
		fx.say("floor.drop_ok", args...)
	case seatSmall:
		fx.say("floor.drop_small", args...)
	default:
		fx.say("floor.drop_busy", args...)
	}
}

// leave clears the highlight a moment after the pointer leaves a tile, unless
// it has entered another one meanwhile: moving across a tile's children fires
// leave and enter in turn.
func (fx *floorFX) leave(id int) {
	g := fx.gen.Add(1)
	rx.After(fx.ctx, 60*time.Millisecond, func() {
		if fx.gen.Load() == g && fx.over.Peek() == id {
			fx.over.Set(0)
		}
	})
}

// drop seats the dragged party at the table, or refuses with a shake.
func (fx *floorFX) drop(id int) {
	p := fx.party.Peek()
	fx.endDrag()
	if p.Wait == 0 || id == 0 {
		return
	}
	tb, ok := fx.st.Tables.Peek(id)
	if !ok {
		return
	}
	if v := seatCheck(tb, p.Size); v != seatOK {
		key := "floor.drop_busy"
		if v == seatSmall {
			key = "floor.drop_small"
		}
		msg := i18n.T(fx.ctx, key, i18n.Str("table", tb.Name), i18n.Str("party", p.Name), i18n.Int("seats", tb.Seats))
		a11y.Announce(fx.ctx, msg, a11y.Assertive)
		fx.st.Toasts.Push(a11y.ToastItem{Title: i18n.T(fx.ctx, "toast.refused"), Message: msg, Level: a11y.ToastWarning, Duration: 5e9})
		s := fx.shakeSig(id)
		s.Set(s.Peek() + 1)
		return
	}
	if fx.st.Do(func(w *pos.World) error { _, err := w.SeatWait(p.Wait, id, "s1"); return err }) {
		fx.landedSig(id).Set(true)
		msg := i18n.T(fx.ctx, "floor.drop_seated", i18n.Str("table", tb.Name), i18n.Str("party", p.Name))
		a11y.Announce(fx.ctx, msg, a11y.Polite)
		fx.st.Notify("floor.seated_title", msg)
	}
}

// waitRow returns what a waitlist row needs to be draggable and the grip that
// carries the party by touch or pen.
func (fx *floorFX) waitRow(ctx context.Context, e pos.WaitEntry) (row h.Item, grip func(children ...h.Item) h.Node) {
	party := dragParty{Wait: e.ID, Size: e.Size, Name: e.Name}
	gx := anim.NewDragSpring(ctx, 0, anim.DragConfig{Spring: anim.SpringSnappy})
	gy := anim.NewDragSpring(ctx, 0, anim.DragConfig{Spring: anim.SpringSnappy})
	mine := rx.New(false)
	gripRef := &h.ElRef{}
	var ptr pointerDrag

	reset := func() {
		ptr = pointerDrag{}
		mine.Set(false)
		gx.SnapTo(0)
		gy.SnapTo(0)
	}
	down := func(ev h.Event) {
		if ev.PointerType() == "mouse" || !ev.IsPrimaryButton() {
			return
		}
		ptr = pointerDrag{active: true, id: ev.PointerID(), sx: ev.ClientX(), sy: ev.ClientY()}
	}
	move := func(ev h.Event) {
		if !ptr.active || ev.PointerID() != ptr.id {
			return
		}
		now := time.Now()
		if !ptr.moved {
			if math.Hypot(ev.ClientX()-ptr.sx, ev.ClientY()-ptr.sy) < 6 {
				return
			}
			// Capture waits for real movement, so a plain tap still reaches the
			// buttons of the row.
			ptr.moved = true
			gripRef.SetPointerCapture(ptr.id)
			fx.party.Set(party)
			mine.Set(true)
			gx.Start(ptr.sx, now)
			gy.Start(ptr.sy, now)
		}
		gx.Move(ev.ClientX(), now)
		gy.Move(ev.ClientY(), now)
		if id := hitTile(fx.rects(), ev.ClientX(), ev.ClientY()); id != 0 {
			fx.enter(id)
		} else {
			fx.over.Set(0)
		}
	}
	up := func(ev h.Event) {
		if !ptr.active || ev.PointerID() != ptr.id {
			return
		}
		moved := ptr.moved
		hit := hitTile(fx.rects(), ev.ClientX(), ev.ClientY())
		gripRef.ReleasePointerCapture(ptr.id)
		reset()
		if moved {
			fx.drop(hit)
		}
	}
	cancel := func(h.Event) {
		if !ptr.active {
			return
		}
		moved := ptr.moved
		reset()
		if moved {
			fx.endDrag()
		}
	}
	row = h.Group(
		h.Attr("draggable", "true"), dragRowPos,
		css.BindPx("--gx", gx.Position), css.BindPx("--gy", gy.Position),
		css.When(mine.Get, dragRowUp),
		h.OnDragStart(func(h.Event) {
			fx.party.Set(party)
			fx.say("floor.drag_start", i18n.Str("party", e.Name))
		}),
		h.OnDragEnd(func(h.Event) { fx.endDrag() }),
	)
	grip = func(children ...h.Item) h.Node {
		items := append([]h.Item{gripSheet, h.Ref(gripRef), h.TestID("wait-grip-" + strconv.Itoa(e.ID)),
			h.OnPointerDown(down), h.OnPointerMove(move), h.OnPointerUp(up),
			h.OnPointerCancel(cancel), h.OnLostPointerCapture(cancel)}, children...)
		return h.Span(items...)
	}
	return row, grip
}

// ---- tiles ----

// tapTile is a click, Enter or Space on a tile. A free table waits a moment
// before it opens the seat dialog, so that a double click can seat a walk-in
// at once instead.
func (fx *floorFX) tapTile(tb TableView, ev h.Event) {
	if tb.Status != pos.Free {
		fx.d.tap(tb)
		return
	}
	if ev.Detail() >= 2 {
		return
	}
	fx.cancelTap()
	fx.tapStop = rx.After(fx.ctx, 280*time.Millisecond, func() {
		fx.tapStop = nil
		if cur, ok := fx.st.Tables.Peek(tb.ID); ok {
			fx.d.tap(cur)
		}
	})
}

func (fx *floorFX) cancelTap() {
	if fx.tapStop != nil {
		fx.tapStop()
		fx.tapStop = nil
	}
}

// quickSeat seats a walk-in of two (or the table's seats, if fewer) at a free
// table without a dialog.
func (fx *floorFX) quickSeat(tb TableView) {
	fx.cancelTap()
	cur, ok := fx.st.Tables.Peek(tb.ID)
	if !ok || cur.Status != pos.Free || cur.MergedInto != 0 {
		return
	}
	covers := min(2, cur.Seats)
	if fx.st.Do(func(w *pos.World) error { _, err := w.Seat(cur.ID, covers, "s1", ""); return err }) {
		fx.landedSig(cur.ID).Set(true)
		msg := i18n.T(fx.ctx, "floor.quick_seated", i18n.Str("table", cur.Name))
		a11y.Announce(fx.ctx, msg, a11y.Polite)
		fx.st.Notify("floor.seated_title", msg)
	}
}

func (fx *floorFX) openMenu(id int, x, y float64) {
	fx.cancelTap()
	fx.menuTable.Set(id)
	fx.cur.Set(id)
	fx.menu.ShowAt(x, y)
}

// tileItems are the interactions of one table tile.
func (fx *floorFX) tileItems(row rx.Read[TableView], firstID int) h.Item {
	id := row.Peek().ID
	ref := &h.ElRef{}
	fx.refs[id] = ref
	shake, landed := fx.shakeSig(id), fx.landedSig(id)
	verdict := func(t *rx.Track) seatVerdict { return seatCheck(row.Get(t), fx.party.Get(t).Size) }
	dragging := func(t *rx.Track) bool { return fx.party.Get(t).Wait != 0 }
	over := func(t *rx.Track) bool { return dragging(t) && fx.over.Get(t) == id }
	return h.Group(
		h.Ref(ref),
		h.OnUnmount(func(*h.ElRef) { delete(fx.refs, id) }),
		h.BindAttr("tabindex", func(t *rx.Track) string {
			if c := fx.cur.Get(t); c == id || (c == 0 && id == firstID) {
				return "0"
			}
			return "-1"
		}),
		h.OnFocusIn(func(h.Event) { fx.cur.Set(id) }),
		anim.Replay(shake.Get, shakeAnim),
		css.When(landed.Get, landedSheet),
		h.OnAnimationEnd(func(ev h.Event) {
			if ev.AnimationName() == "rest-landed" {
				landed.Set(false)
			}
		}),
		css.When(func(t *rx.Track) bool { return over(t) && verdict(t) == seatOK }, dropHot),
		css.When(func(t *rx.Track) bool { return over(t) && verdict(t) != seatOK }, dropNo),
		css.When(func(t *rx.Track) bool { return dragging(t) && fx.over.Get(t) != id && verdict(t) == seatOK }, dropCan),
		h.OnDragOver(func(h.Event) {}, h.Prevent()),
		h.OnDragEnter(func(h.Event) { fx.enter(id) }, h.Prevent()),
		h.OnDragLeave(func(h.Event) { fx.leave(id) }),
		h.OnDrop(func(h.Event) { fx.drop(id) }, h.Prevent()),
		h.OnDblClick(func(h.Event) { fx.quickSeat(row.Peek()) }),
		h.OnContextMenu(func(ev h.Event) {
			ev.PreventDefault()
			fx.openMenu(id, ev.ClientX(), ev.ClientY())
		}),
		h.OnKeyDown(func(ev h.Event) {
			if ev.Key() == "ContextMenu" || (ev.Key() == "F10" && ev.ShiftKey()) {
				ev.PreventDefault()
				r := ref.BoundingRect()
				fx.openMenu(id, r.Left+24, r.Bottom-8)
			}
		}),
		h.LongPress(500*time.Millisecond,
			func(ev h.Event) { fx.openMenu(id, ev.ClientX(), ev.ClientY()) },
			func(ev h.Event) { fx.tapTile(row.Peek(), ev) }),
	)
}

// gridKeys moves focus across the tiles with the arrow keys.
func (fx *floorFX) gridKeys() h.Item {
	return h.OnKeyDown(func(ev h.Event) {
		switch ev.Key() {
		case "ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown":
		default:
			return
		}
		if ev.CtrlKey() || ev.AltKey() || ev.MetaKey() || ev.ShiftKey() || fx.menu.Menu().OpenSignal().Peek() {
			return
		}
		ev.PreventDefault()
		cur := fx.cur.Peek()
		if next := neighbour(fx.rects(), cur, ev.Key()); next != cur {
			if ref := fx.refs[next]; ref != nil {
				ref.Focus()
			}
		}
	})
}

// panelAttrs highlights a panel of the floor while focus is inside it.
func (fx *floorFX) panelAttrs(id string) h.Item {
	return h.Group(panelBase, h.Attr("data-panel", id),
		css.When(func(t *rx.Track) bool { return fx.panel.Get(t) == id }, panelOn),
		h.BindAttr("data-active", func(t *rx.Track) string {
			if fx.panel.Get(t) == id {
				return "true"
			}
			return "false"
		}),
		h.OnFocusIn(func(h.Event) { fx.panel.Set(id) }),
		h.OnFocusOut(func(h.Event) { fx.panel.Set("") }))
}

// renderMenu is the table menu, built on the framework's a11y context menu:
// role menu, arrow keys, type-ahead, Escape and outside-click dismissal.
func (fx *floorFX) renderMenu(ctx context.Context) h.Node {
	cm := fx.menu
	return h.If(cm.Menu().OpenSignal().Get, func(context.Context) h.Node {
		items := []h.Item{ctxPop, h.TestID("table-menu"), cm.List(),
			css.BindPx("--cx", func(t *rx.Track) float64 { return cm.Position(t).X }),
			css.BindPx("--cy", func(t *rx.Track) float64 { return cm.Position(t).Y })}
		for i, it := range cm.Menu().Items() {
			items = append(items, h.Li(ctxItem, cm.Item(i), h.TestID(it.ID), h.Text(it.LabelFn)))
		}
		return h.Ul(items...)
	})
}
