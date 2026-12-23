package anim

import (
	"context"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/graphics"
)

const (
	defaultFLIPDuration = 250 * time.Millisecond
	defaultFLIPEasing   = "cubic-bezier(0.2, 0, 0, 1)"
	flipDeltaThreshold  = 0.5
)

// FLIPOpts configures 4-phase batched FLIP animations for ForFLIP.
type FLIPOpts struct {
	// Duration is the move, and default Enter and Exit, duration. A
	// non-positive value selects 250 ms, so Duration: 0 does not turn
	// movement off; set DisableMove for that.
	Duration  time.Duration
	Easing    string
	Enter     *Transition
	Exit      *Transition
	PopLayout bool
	// DisableMove turns off the move phase only: surviving rows jump to their
	// new position without rectangle reads or animation handles. Enter and
	// Exit transitions still run. The context motion preference still applies.
	DisableMove bool
}

type exitingRow struct {
	el   view.ElementHandle
	anim *graphics.AnimationHandle
	done func()
	rect view.Rect
}

type flipState struct {
	opts FLIPOpts

	mu          sync.Mutex
	parentOwner *rx.Owner
	motionOnce  sync.Once
	nextToken   uint64
	rowTokens   map[string]uint64
	mounted     map[string]view.ElementHandle
	firstRects  map[string]view.Rect
	activeAnims map[string]*graphics.AnimationHandle
	exiting     map[string]*exitingRow
	reduced     bool
}

func newFLIPState(opts FLIPOpts) *flipState {
	if opts.Duration <= 0 {
		opts.Duration = defaultFLIPDuration
	}
	if opts.Easing == "" {
		opts.Easing = defaultFLIPEasing
	}
	return &flipState{
		opts:        opts,
		rowTokens:   make(map[string]uint64),
		mounted:     make(map[string]view.ElementHandle),
		firstRects:  make(map[string]view.Rect),
		activeAnims: make(map[string]*graphics.AnimationHandle),
		exiting:     make(map[string]*exitingRow),
	}
}

func (st *flipState) initMotion(rowCtx context.Context) {
	st.motionOnce.Do(func() {
		watchCtx := rowCtx
		st.mu.Lock()
		po := st.parentOwner
		st.mu.Unlock()
		if po != nil && !po.Disposed() {
			watchCtx = rx.WithOwner(rowCtx, po)
		}
		if o, ok := rx.OwnerFromContext(watchCtx); ok && !o.Disposed() {
			pref := MotionPreference(watchCtx)
			rx.WatchSync(watchCtx, func(t *rx.Track) {
				st.setReduced(pref(t))
			})
		}
	})
}

// setReduced records the reduced-motion preference. When it turns on, every
// move, enter and exit animation in flight is cancelled and each leaving row
// is released once. Cancelling drops the finish callbacks, and the exiting map
// is emptied first, so a late finish cannot release a row twice.
func (st *flipState) setReduced(r bool) {
	st.mu.Lock()
	was := st.reduced
	st.reduced = r
	if !r || was {
		st.mu.Unlock()
		return
	}
	active := make([]*graphics.AnimationHandle, 0, len(st.activeAnims))
	for k, a := range st.activeAnims {
		active = append(active, a)
		delete(st.activeAnims, k)
	}
	leaving := make([]*exitingRow, 0, len(st.exiting))
	for k, ex := range st.exiting {
		leaving = append(leaving, ex)
		delete(st.exiting, k)
	}
	clear(st.firstRects)
	st.mu.Unlock()

	for _, a := range active {
		a.Cancel()
	}
	for _, ex := range leaving {
		if ex.anim != nil {
			ex.anim.Cancel()
		}
		if ex.done != nil {
			ex.done()
		}
	}
}

func (st *flipState) allocRowToken(key string) uint64 {
	st.mu.Lock()
	st.nextToken++
	tok := st.nextToken
	st.rowTokens[key] = tok
	st.mu.Unlock()
	return tok
}

// ForFLIP renders a keyed list with a 4-phase batched WAAPI FLIP loop
// (BeforeReorder batch read -> DOM commit -> AfterReorder batch read + batch play
// using independent translate with composite: "add"), optional PopLayout exit
// animations with mid-exit key re-adoption, and prefers-reduced-motion support.
func ForFLIP[K comparable, T any](list *rx.KeyedList[K, T], opts FLIPOpts, render func(rowCtx context.Context, item rx.Read[T], idx rx.Read[int]) h.Node) h.Node {
	if list == nil || render == nil {
		return h.None()
	}

	st := newFLIPState(opts)

	return &view.ForNode{
		Rows: func(tok view.TrackToken) []view.ForRow {
			t := toTrack(tok)
			if t != nil {
				if po := t.Owner(); po != nil && !po.Disposed() {
					st.mu.Lock()
					if st.parentOwner == nil {
						st.parentOwner = po
					}
					st.mu.Unlock()
				}
			}
			snap := list.RowsSnapshot(t)
			rows := make([]view.ForRow, len(snap))
			for i := range snap {
				r := snap[i]
				keyStr := h.KeyString(r.Key)
				rows[i] = view.ForRow{
					Key: keyStr,
					Render: func(rowCtx context.Context) view.Node {
						st.initMotion(rowCtx)
						if o, ok := rx.OwnerFromContext(rowCtx); ok && !o.Disposed() {
							rowTok := st.allocRowToken(keyStr)
							o.OnCleanup(func() {
								st.cleanupRow(keyStr, rowTok)
							})
						}
						return render(rowCtx, r.Item, r.Index)
					},
				}
			}
			return rows
		},
		BeforeReorder: st.beforeReorder,
		AfterReorder:  st.afterReorder,
		OnRowMount:    st.onRowMount,
		OnRowExit:     st.onRowExit,
	}
}

// beforeReorder executes FLIP Phase 1: batch-read BoundingRect of all mounted rows
// before any DOM mutations occur.
func (st *flipState) beforeReorder() {
	st.mu.Lock()
	reduced := st.reduced
	if reduced || st.opts.DisableMove {
		clear(st.firstRects)
		st.mu.Unlock()
		return
	}
	snapshot := make(map[string]view.ElementHandle, len(st.mounted))
	for k, el := range st.mounted {
		snapshot[k] = el
	}
	st.mu.Unlock()

	rects := make(map[string]view.Rect, len(snapshot))
	for k, el := range snapshot {
		if el != nil && el.IsConnected() {
			rects[k] = el.BoundingRect()
		}
	}

	st.mu.Lock()
	st.firstRects = rects
	st.mu.Unlock()
}

// afterReorder executes FLIP Phase 3 (batch-read new rects) followed by Phase 4
// (batch-play WAAPI translate animations with composite: "add").
func (st *flipState) afterReorder() {
	st.mu.Lock()
	reduced := st.reduced
	firstRects := st.firstRects
	st.firstRects = make(map[string]view.Rect)
	if reduced || st.opts.DisableMove || len(firstRects) == 0 {
		st.mu.Unlock()
		return
	}
	targets := make(map[string]view.ElementHandle, len(firstRects))
	for k := range firstRects {
		if el, ok := st.mounted[k]; ok && el != nil {
			targets[k] = el
		}
	}
	st.mu.Unlock()

	// Phase 3: Batch-read all new BoundingRects before any writes/animations.
	type move struct {
		key string
		el  view.ElementHandle
		dx  float64
		dy  float64
	}
	moves := make([]move, 0, len(targets))
	for k, el := range targets {
		if !el.IsConnected() {
			continue
		}
		last := el.BoundingRect()
		first := firstRects[k]
		dx, dy := computeFLIPDelta(first, last)
		if math.Abs(dx) >= flipDeltaThreshold || math.Abs(dy) >= flipDeltaThreshold {
			moves = append(moves, move{key: k, el: el, dx: dx, dy: dy})
		}
	}

	// Phase 4: Batch-play WAAPI animations using independent translate + composite: "add".
	for _, m := range moves {
		st.cancelActive(m.key)
		keyframes := []graphics.Keyframe{
			{"translate": formatTranslate(m.dx, m.dy)},
			{"translate": "0px 0px"},
		}
		anim := graphics.Animate(m.el, keyframes, graphics.AnimOptions{
			Duration:  st.opts.Duration,
			Easing:    st.opts.Easing,
			Composite: "add",
		})
		st.trackActive(m.key, anim)
	}
}

func (st *flipState) onRowMount(key string, el view.ElementHandle) {
	var readopt *exitingRow

	st.mu.Lock()
	if ex, ok := st.exiting[key]; ok {
		readopt = ex
		delete(st.exiting, key)
		if _, hasFirst := st.firstRects[key]; !hasFirst {
			st.firstRects[key] = ex.rect
		}
	}
	st.mu.Unlock()

	if readopt != nil {
		if readopt.anim != nil {
			readopt.anim.Cancel()
		}
		if readopt.done != nil {
			readopt.done()
		}
	}

	st.mu.Lock()
	st.mounted[key] = el
	reduced := st.reduced
	st.mu.Unlock()

	if !reduced && st.opts.Enter != nil && len(st.opts.Enter.Enter) > 0 && el != nil && canPlay(el) {
		dur := st.opts.Enter.Duration
		if dur <= 0 {
			dur = st.opts.Duration
		}
		easing := st.opts.Enter.Easing
		if easing == "" {
			easing = st.opts.Easing
		}
		st.cancelActive(key)
		anim := graphics.Animate(el, st.opts.Enter.Enter, graphics.AnimOptions{
			Duration: dur,
			Easing:   easing,
			Fill:     st.opts.Enter.enterTiming().enterFill("forwards"),
			Delay:    st.opts.Enter.Delay,
		})
		st.trackActive(key, anim)
	}
}

func (st *flipState) onRowExit(key string, el view.ElementHandle, done func()) bool {
	st.mu.Lock()
	delete(st.mounted, key)
	reduced := st.reduced
	firstRect, hasFirst := st.firstRects[key]
	st.mu.Unlock()

	st.cancelActive(key)

	if reduced || st.opts.Exit == nil || len(st.opts.Exit.Exit) == 0 || el == nil {
		return false
	}

	rect := firstRect
	if !hasFirst && el.IsConnected() {
		rect = el.BoundingRect()
	}
	if st.opts.PopLayout {
		applyPopLayout(el, rect)
	}
	markExitingInert(el)

	dur := st.opts.Exit.Duration
	if dur <= 0 {
		dur = st.opts.Duration
	}
	easing := st.opts.Exit.Easing
	if easing == "" {
		easing = st.opts.Easing
	}

	anim := graphics.Animate(el, st.opts.Exit.Exit, graphics.AnimOptions{
		Duration: dur,
		Easing:   easing,
		Fill:     "forwards",
		Delay:    st.opts.Exit.ExitDelay,
	})

	ex := &exitingRow{
		el:   el,
		anim: anim,
		done: done,
		rect: rect,
	}

	st.mu.Lock()
	st.exiting[key] = ex
	st.mu.Unlock()

	anim.OnFinish(func() {
		st.mu.Lock()
		cur, ok := st.exiting[key]
		if ok && cur == ex {
			delete(st.exiting, key)
		} else {
			ok = false
		}
		st.mu.Unlock()
		if ok && ex.done != nil {
			ex.done()
		}
	})

	return true
}

// markExitingInert makes a leaving row inert and hidden from assistive tech for
// the length of its exit animation, matching anim.Presence. Without it, a fading
// row keeps receiving pointer events over the content beneath it. Handles that
// cannot write attributes are left unchanged.
func markExitingInert(el view.ElementHandle) {
	setter, ok := el.(interface{ SetAttr(name, value string) })
	if !ok {
		return
	}
	setter.SetAttr("inert", "")
	setter.SetAttr("aria-hidden", "true")
}

func (st *flipState) trackActive(key string, anim *graphics.AnimationHandle) {
	if anim == nil {
		return
	}
	st.mu.Lock()
	st.activeAnims[key] = anim
	st.mu.Unlock()

	anim.OnFinish(func() {
		st.mu.Lock()
		if st.activeAnims[key] == anim {
			delete(st.activeAnims, key)
		}
		st.mu.Unlock()
	})
}

func (st *flipState) cancelActive(key string) {
	st.mu.Lock()
	anim := st.activeAnims[key]
	delete(st.activeAnims, key)
	st.mu.Unlock()

	if anim != nil {
		anim.Cancel()
	}
}

func (st *flipState) cleanupRow(key string, tok uint64) {
	st.mu.Lock()
	if st.rowTokens[key] != tok {
		st.mu.Unlock()
		return
	}
	delete(st.rowTokens, key)
	delete(st.mounted, key)
	ex := st.exiting[key]
	delete(st.exiting, key)
	anim := st.activeAnims[key]
	delete(st.activeAnims, key)
	st.mu.Unlock()

	if anim != nil {
		anim.Cancel()
	}
	if ex != nil && ex.anim != nil {
		ex.anim.Cancel()
	}
}

func computeFLIPDelta(first, last view.Rect) (dx, dy float64) {
	return first.Left - last.Left, first.Top - last.Top
}

func formatTranslate(dx, dy float64) string {
	var buf [64]byte
	b := strconv.AppendFloat(buf[:0], dx, 'f', 2, 64)
	b = append(b, "px "...)
	b = strconv.AppendFloat(b, dy, 'f', 2, 64)
	b = append(b, "px"...)
	return string(b)
}
