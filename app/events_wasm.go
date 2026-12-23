//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/routerbridge"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/internal/wasmel"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const evExpandoProp = "__fwEv"

var nextEventManagerID atomic.Uint64

type delegatedKey struct {
	domEvent string
	capture  bool
}

type eventEntry struct {
	// trace names the last activation in dev performance spans. It is empty
	// without -tags fwdev, and first so that it then takes no space.
	trace   eventTrace
	handler view.EventHandler
	owner   *rx.Owner
	ctx     context.Context

	mu          sync.Mutex
	timer       *time.Timer
	lastRun     time.Time
	throttled   bool
	pendingData view.EventData
}

type elementEventSlot struct {
	el          js.Value
	ctx         context.Context // scope of the Bind* callbacks; entries carry their own
	entries     []*eventEntry
	onInput     func(el js.Value)
	onChange    func(el js.Value)
	onCompStart func()
	onCompEnd   func(el js.Value)
}

type eventManager struct {
	rt           *wasmRuntime
	expandoProp  string
	mu           sync.Mutex
	nextID       uint32
	nextDirectID uint64
	slots        map[uint32]*elementEventSlot
	delegated    map[delegatedKey]js.Func
	direct       map[uint64]directListener
	installed    bool
	// clock supplies the time for leading-only throttles. Nil means time.Now;
	// tests set it to drive the interval boundary deterministically.
	clock func() time.Time
}

type directListener struct {
	el    js.Value
	event string
	opts  js.Value
	fn    js.Func
}

func newEventManager(rt *wasmRuntime) *eventManager {
	mgrID := nextEventManagerID.Add(1)
	return &eventManager{
		rt:          rt,
		expandoProp: evExpandoProp + "_" + strconv.FormatUint(mgrID, 36),
		slots:       make(map[uint32]*elementEventSlot, 64),
		delegated:   make(map[delegatedKey]js.Func, 16),
		direct:      make(map[uint64]directListener),
	}
}

func (em *eventManager) install() {
	em.mu.Lock()
	if em.installed {
		em.mu.Unlock()
		return
	}
	em.installed = true
	em.mu.Unlock()

	em.rt.rootOwner.OnCleanup(func() {
		em.dispose()
	})
}

func (em *eventManager) dispose() {
	em.mu.Lock()
	delegated := em.delegated
	em.delegated = make(map[delegatedKey]js.Func)
	direct := em.direct
	em.direct = make(map[uint64]directListener)
	slots := em.slots
	em.slots = make(map[uint32]*elementEventSlot)
	em.installed = false
	em.mu.Unlock()

	for _, s := range slots {
		for _, e := range s.entries {
			e.stopTimer()
		}
	}

	doc := em.rt.js.doc
	if !doc.IsUndefined() && !doc.IsNull() {
		for k, fn := range delegated {
			doc.Call("removeEventListener", k.domEvent, fn, k.capture)
			fn.Release()
		}
	} else {
		for _, fn := range delegated {
			fn.Release()
		}
	}

	for _, dl := range direct {
		if !dl.el.IsUndefined() && !dl.el.IsNull() {
			dl.el.Call("removeEventListener", dl.event, dl.fn, dl.opts)
		}
		dl.fn.Release()
	}
}

func (e *eventEntry) stopTimer() {
	e.mu.Lock()
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.throttled = false
	e.pendingData = view.EventData{}
	e.mu.Unlock()
}

func isDirectOnlyEvent(name string) bool {
	switch name {
	case "mouseenter", "mouseleave", "pointerenter", "pointerleave", "reset":
		return true
	default:
		return false
	}
}

// isInterventionEvent reports whether Chrome treats listeners for name on
// document, window or body as passive by default (the "intervention"), so a
// preventDefault call from the root delegate is ignored.
func isInterventionEvent(name string) bool {
	switch name {
	case "wheel", "mousewheel", "touchstart", "touchmove":
		return true
	default:
		return false
	}
}

// needsNonPassiveDirect reports whether h must bypass root delegation. The
// root delegate for an intervention event is passive, so a handler that asks
// to prevent default there could not cancel scrolling. Such handlers get one
// non-passive listener on their own element instead of making the shared
// document listener non-passive, which would make every wheel and touch
// gesture on the page wait for Go before scrolling. Handlers without Prevent
// keep the passive delegate. This is the one exception to the rule of at most
// one js.FuncOf per event type, and only handlers that request Prevent pay it.
func needsNonPassiveDirect(h view.EventHandler) bool {
	return h.Prevent && !h.Passive && isInterventionEvent(h.Event)
}

func isNonBubblingDelegatedEvent(name string) bool {
	switch name {
	case "focus", "blur",
		"close", "cancel", "invalid", "scroll", "scrollend", "resize", "selectionchange",
		"load", "error", "abort", "loadstart", "loadend", "progress",
		"toggle", "beforetoggle",
		"play", "pause", "ended", "playing", "waiting", "seeking", "seeked",
		"timeupdate", "durationchange", "loadedmetadata", "loadeddata",
		"canplay", "canplaythrough", "ratechange", "volumechange",
		"stalled", "suspend", "emptied":
		return true
	default:
		return false
	}
}

func mapDelegatedEvent(name string, _ bool) (domEvent string, logicalEvent string) {
	// focus and blur are delegated in capture phase as non-bubbling events so
	// explicit bubbling focusin/focusout listeners dispatch cleanly without
	// colliding with focus/blur.
	return name, name
}

func (em *eventManager) ensureDelegator(domEvent string, capture bool) {
	key := delegatedKey{domEvent: domEvent, capture: capture}
	em.mu.Lock()
	if _, exists := em.delegated[key]; exists {
		em.mu.Unlock()
		return
	}
	doc := em.rt.js.doc
	if doc.IsUndefined() || doc.IsNull() {
		em.mu.Unlock()
		return
	}
	fn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		em.dispatch(domEvent, capture, args[0])
		return nil
	})
	em.delegated[key] = fn
	em.mu.Unlock()

	doc.Call("addEventListener", domEvent, fn, capture)
}

func (em *eventManager) allocSlot(ctx context.Context, el js.Value) (uint32, *elementEventSlot) {
	em.mu.Lock()
	if existing := el.Get(em.expandoProp); existing.Type() == js.TypeNumber {
		id := uint32(existing.Int())
		if slot, ok := em.slots[id]; ok && slot.el.Equal(el) {
			em.mu.Unlock()
			return id, slot
		}
	}
	em.nextID++
	id := em.nextID
	slot := &elementEventSlot{el: el, ctx: ctx}
	em.slots[id] = slot
	em.mu.Unlock()

	el.Set(em.expandoProp, id)

	if o, ok := rx.OwnerFromContext(ctx); ok && o != nil {
		o.OnCleanup(func() {
			em.mu.Lock()
			s := em.slots[id]
			delete(em.slots, id)
			em.mu.Unlock()
			if s != nil {
				for _, e := range s.entries {
					e.stopTimer()
				}
				s.el = js.Undefined()
				s.entries = nil
				s.onInput = nil
				s.onChange = nil
				s.onCompStart = nil
				s.onCompEnd = nil
			}
		})
	}
	return id, slot
}

func (em *eventManager) attachHandler(ctx context.Context, el js.Value, h view.EventHandler) {
	if h.Event == "" || h.Fn == nil {
		return
	}
	owner, _ := rx.OwnerFromContext(ctx)

	// Direct listeners are used for passive listeners, Prevent on intervention events, and enter/leave events
	// whose semantics differ from capture delegation. Non-bubbling events use
	// capture-phase delegation on document matching only at target.
	if isDirectOnlyEvent(h.Event) || h.Passive || needsNonPassiveDirect(h) {
		em.attachDirect(ctx, owner, el, h)
		return
	}

	domEvent, logicalEvent := mapDelegatedEvent(h.Event, h.Capture)
	delegateCapture := h.Capture || isNonBubblingDelegatedEvent(h.Event)
	em.ensureDelegator(domEvent, delegateCapture)

	hCopy := h
	hCopy.Event = logicalEvent
	entry := &eventEntry{
		handler: hCopy,
		owner:   owner,
		ctx:     ctx,
	}

	_, slot := em.allocSlot(ctx, el)
	em.mu.Lock()
	slot.entries = append(slot.entries, entry)
	em.mu.Unlock()
}

func (em *eventManager) attachGlobal(ctx context.Context, gh view.GlobalEventHandler) {
	if gh.Handler.Event == "" || gh.Handler.Fn == nil {
		return
	}
	var target js.Value
	switch gh.Target {
	case "document":
		target = em.rt.js.doc
	case "window":
		target = em.rt.js.win
	default:
		return
	}
	if target.IsUndefined() || target.IsNull() {
		return
	}
	handler := gh.Handler
	if isActive := routerbridge.ActiveGuard(ctx); isActive != nil && handler.Fn != nil {
		origFn := handler.Fn
		handler.Fn = func(data view.EventData) {
			if !isActive() {
				return
			}
			origFn(data)
		}
	}
	owner, _ := rx.OwnerFromContext(ctx)
	em.attachDirect(ctx, owner, target, handler)
	if gh.OnAttach != nil {
		gh.OnAttach(ctx)
	}
}

func (em *eventManager) attachDirect(ctx context.Context, owner *rx.Owner, el js.Value, h view.EventHandler) {
	entry := &eventEntry{
		handler: h,
		owner:   owner,
		ctx:     ctx,
	}

	opts := em.rt.js.objectObj.New()
	opts.Set("capture", h.Capture)
	opts.Set("passive", h.Passive)

	fn := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		ev := args[0]
		stopped := false
		em.invokeEntry(entry, ev, el, &stopped)
		return nil
	})

	el.Call("addEventListener", h.Event, fn, opts)

	em.mu.Lock()
	em.nextDirectID++
	did := em.nextDirectID
	if em.direct == nil {
		em.direct = make(map[uint64]directListener)
	}
	em.direct[did] = directListener{
		el:    el,
		event: h.Event,
		opts:  opts,
		fn:    fn,
	}
	em.mu.Unlock()

	if owner != nil {
		owner.OnCleanup(func() {
			entry.stopTimer()
			em.mu.Lock()
			_, ok := em.direct[did]
			if ok {
				delete(em.direct, did)
			}
			em.mu.Unlock()
			if ok {
				el.Call("removeEventListener", h.Event, fn, opts)
				fn.Release()
			}
		})
	}
}

func (em *eventManager) attachBindValue(ctx context.Context, el js.Value, onInput func(js.Value), onCompStart func(), onCompEnd func(js.Value)) {
	em.ensureDelegator("input", false)
	em.ensureDelegator("compositionstart", false)
	em.ensureDelegator("compositionend", false)

	_, slot := em.allocSlot(ctx, el)
	em.mu.Lock()
	slot.onInput = onInput
	slot.onCompStart = onCompStart
	slot.onCompEnd = onCompEnd
	em.mu.Unlock()
}

func (em *eventManager) attachBindChange(ctx context.Context, el js.Value, onChange func(js.Value)) {
	em.ensureDelegator("change", false)

	_, slot := em.allocSlot(ctx, el)
	em.mu.Lock()
	slot.onChange = onChange
	em.mu.Unlock()
}

func (em *eventManager) dispatch(domEvent string, capture bool, ev js.Value) {
	logicalEvent := domEvent

	target := ev.Get("target")
	if target.IsUndefined() || target.IsNull() {
		return
	}

	// A listener on document sees the shadow host as target; the composed path
	// starts at the real origin inside the shadow tree (CL-10).
	inShadow := !jsNil(target.Get("shadowRoot"))
	if inShadow {
		target = ev.Call("composedPath").Index(0)
	}

	// Snapshot the propagation path (target to root, crossing shadow roots via
	// their host) before invoking any handlers so removing an element during
	// dispatch does not cut off bubbling to ancestor handlers (matching the DOM
	// Events composed path).
	var idBuf [16]uint32
	ids := idBuf[:0]
	targetHasSlot := false
	first := true
	for cur := target; !jsNil(cur); {
		if v := cur.Get(em.expandoProp); v.Type() == js.TypeNumber {
			targetHasSlot = targetHasSlot || first
			ids = append(ids, uint32(v.Int()))
		}
		first = false
		next := cur.Get("parentNode")
		if jsNil(next) && inShadow {
			next = cur.Get("host")
		}
		cur = next
	}
	stopped := false

	// Capture-phase dispatch walks from root down to target.
	if capture {
		nonBubbling := isNonBubblingDelegatedEvent(logicalEvent)
		for i := len(ids) - 1; i >= 0 && !stopped; i-- {
			isTarget := i == 0 && targetHasSlot
			em.dispatchOnSlot(ids[i], domEvent, logicalEvent, true, nonBubbling && isTarget, ev, target, &stopped)
		}
		return
	}
	for _, id := range ids {
		em.dispatchOnSlot(id, domEvent, logicalEvent, false, false, ev, target, &stopped)
		if stopped {
			break
		}
	}
}

// callBindElCallback and callBindVoidCallback mark ctx's dispatch scope for the
// duration of a synchronous Bind* callback. Work the callback hands to app.Go,
// rx.Action or rx.Resource runs on a stripped context and is not marked.
func callBindElCallback(ctx context.Context, fn func(js.Value), el js.Value) {
	defer jsutil.EnterEventDispatch(ctx)()
	fn(el)
}

func callBindVoidCallback(ctx context.Context, fn func()) {
	defer jsutil.EnterEventDispatch(ctx)()
	fn()
}

func (em *eventManager) dispatchOnSlot(id uint32, domEvent, logicalEvent string, capture, allowNonCaptureAtTarget bool, ev, target js.Value, stopped *bool) {
	em.mu.Lock()
	slot := em.slots[id]
	if slot == nil {
		em.mu.Unlock()
		return
	}
	var (
		onInput     = slot.onInput
		onChange    = slot.onChange
		onCompStart = slot.onCompStart
		onCompEnd   = slot.onCompEnd
		slotEl      = slot.el
		slotCtx     = slot.ctx
	)
	var matched []*eventEntry
	for _, e := range slot.entries {
		eventMatch := e.handler.Event == logicalEvent || (!capture && e.handler.Event == domEvent)
		if eventMatch && (e.handler.Capture == capture || allowNonCaptureAtTarget) {
			matched = append(matched, e)
		}
	}
	em.mu.Unlock()

	if !capture && slotEl.Equal(target) {
		switch logicalEvent {
		case "input":
			if onInput != nil {
				callBindElCallback(slotCtx, onInput, slotEl)
			}
		case "change":
			if onChange != nil {
				callBindElCallback(slotCtx, onChange, slotEl)
			}
		case "compositionstart":
			if onCompStart != nil {
				callBindVoidCallback(slotCtx, onCompStart)
			}
		case "compositionend":
			if onCompEnd != nil {
				callBindElCallback(slotCtx, onCompEnd, slotEl)
			}
		}
	}

	// Standard DOM stopPropagation finishes remaining handlers on the current
	// element before halting propagation to ancestor/descendant elements in dispatch.
	for _, e := range matched {
		em.invokeEntry(e, ev, target, stopped)
	}
}

func (em *eventManager) invokeEntry(e *eventEntry, ev, target js.Value, stopped *bool) {
	// A handler whose owner is already disposed must not swallow the browser
	// default or halt propagation for handlers that are still live.
	if e.owner != nil && e.owner.Disposed() {
		return
	}
	if e.handler.Prevent {
		ev.Call("preventDefault")
	}
	if e.handler.Stop {
		ev.Call("stopPropagation")
		*stopped = true
	}

	data := snapshotEventData(ev, target, stopped)
	if devhook.Enabled {
		e.trace.note(target)
	}

	if e.handler.Debounce > 0 {
		delay := e.handler.Debounce
		e.mu.Lock()
		if e.timer != nil {
			e.timer.Stop()
		}
		fire := func() {
			em.execUserHandler(e, data)
		}
		if devhook.Enabled && devhook.TasksEnabled() {
			e.timer = devhook.AfterFunc(delay, "event", e.handler.Event, fire)
		} else {
			e.timer = time.AfterFunc(delay, fire)
		}
		e.mu.Unlock()
		return
	}

	if e.handler.Throttle > 0 {
		interval := e.handler.Throttle
		if e.handler.LeadingOnly {
			// Leading-only mode never schedules a trailing call, so it needs no
			// timer: the first activation runs and later ones are dropped until
			// the interval has elapsed since the last accepted activation.
			now := em.currentTime()
			e.mu.Lock()
			allowed := leadingThrottleAllows(e.lastRun, now, interval)
			if allowed {
				e.lastRun = now
			}
			e.mu.Unlock()
			if allowed {
				em.execUserHandlerSync(e, data)
			}
			return
		}
		now := time.Now()
		e.mu.Lock()
		if !e.throttled && (e.lastRun.IsZero() || now.Sub(e.lastRun) >= interval) {
			e.lastRun = now
			e.mu.Unlock()
			em.execUserHandlerSync(e, data)
			return
		}
		e.pendingData = data
		if !e.throttled {
			e.throttled = true
			rem := interval - now.Sub(e.lastRun)
			if rem < 0 {
				rem = interval
			}
			fire := func() {
				e.mu.Lock()
				e.throttled = false
				e.lastRun = time.Now()
				trailing := e.pendingData
				e.pendingData = view.EventData{}
				e.mu.Unlock()
				em.execUserHandler(e, trailing)
			}
			if devhook.Enabled && devhook.TasksEnabled() {
				e.timer = devhook.AfterFunc(rem, "event", e.handler.Event, fire)
			} else {
				e.timer = time.AfterFunc(rem, fire)
			}
		}
		e.mu.Unlock()
		return
	}

	em.execUserHandlerSync(e, data)
}

func (em *eventManager) execUserHandlerSync(e *eventEntry, data view.EventData) {
	defer jsutil.EnterEventDispatch(e.ctx)()
	// The guard keeps the closure out of production and out of runner-less builds (see rx.Effect).
	if devhook.Enabled && devhook.TasksEnabled() {
		devhook.RunTask("event", e.handler.Event, func() { em.execUserHandler(e, data) })
		return
	}
	em.execUserHandler(e, data)
}

// currentTime returns the event manager's clock, defaulting to time.Now.
func (em *eventManager) currentTime() time.Time {
	if em.clock != nil {
		return em.clock()
	}
	return time.Now()
}

// leadingThrottleAllows centralizes the inclusive interval boundary used by
// leading-only throttles. A zero lastRun represents the first activation.
func leadingThrottleAllows(lastRun, now time.Time, interval time.Duration) bool {
	return lastRun.IsZero() || now.Sub(lastRun) >= interval
}

func (em *eventManager) execUserHandler(e *eventEntry, data view.EventData) {
	if e.owner != nil && e.owner.Disposed() {
		return
	}
	// The span covers the handler and the reactive flush its writes cause, so
	// fw_trace can tie a long frame to the event that produced it.
	if devhook.Enabled {
		defer e.trace.span(e.handler.Event, devhook.NowMs())
	}
	em.rt.rxRT.Batch(func() {
		defer func() {
			if r := recover(); r != nil {
				handleRecoveredPanic(e.ctx, em.rt, e.owner, r)
			}
		}()
		e.handler.Fn(data)
	})
}

func handleRecoveredPanic(ctx context.Context, rt *wasmRuntime, owner *rx.Owner, r any) {
	pe := recoverToPanicError(r)
	if owner != nil && owner.ReportError(pe) {
		return
	}
	if rt != nil {
		rt.reportError(ctx, pe)
	}
}

func snapshotEventData(ev, target js.Value, stopped *bool) view.EventData {
	return wasmel.SnapshotEventData(ev, target, stopped)
}

func jsString(v js.Value) string { return wasmel.JSString(v) }
func jsBool(v js.Value) bool     { return wasmel.JSBool(v) }
func jsInt(v js.Value) int       { return wasmel.JSInt(v) }
func jsFloat(v js.Value) float64 { return wasmel.JSFloat(v) }
