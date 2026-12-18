//go:build js && wasm

package app

import (
	"context"
	"sync"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const evExpandoProp = "__fwEv"

type delegatedKey struct {
	domEvent string
	capture  bool
}

type eventEntry struct {
	handler view.EventHandler
	owner   *rx.Owner
	ctx     context.Context

	mu        sync.Mutex
	timer     *time.Timer
	lastRun   time.Time
	throttled bool
}

type elementEventSlot struct {
	el          js.Value
	entries     []*eventEntry
	onInput     func(el js.Value)
	onChange    func(el js.Value)
	onCompStart func()
	onCompEnd   func(el js.Value)
}

type eventManager struct {
	rt           *wasmRuntime
	mu           sync.Mutex
	nextID       uint32
	nextDirectID uint64
	slots        map[uint32]*elementEventSlot
	delegated    map[delegatedKey]js.Func
	direct       map[uint64]directListener
	installed    bool
}

type directListener struct {
	el    js.Value
	event string
	opts  js.Value
	fn    js.Func
}

func newEventManager(rt *wasmRuntime) *eventManager {
	return &eventManager{
		rt:        rt,
		slots:     make(map[uint32]*elementEventSlot, 64),
		delegated: make(map[delegatedKey]js.Func, 16),
		direct:    make(map[uint64]directListener),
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
	e.mu.Unlock()
}

func isDirectOnlyEvent(name string) bool {
	switch name {
	case "mouseenter", "mouseleave", "pointerenter", "pointerleave":
		return true
	default:
		return false
	}
}

func isNonBubblingDelegatedEvent(name string) bool {
	switch name {
	case "close", "cancel", "invalid", "scroll", "load", "error", "toggle", "reset",
		"play", "pause", "ended", "timeupdate", "canplay", "progress",
		"abort", "emptied", "stalled", "waiting", "loadeddata", "loadedmetadata", "volumechange":
		return true
	default:
		return false
	}
}

func mapDelegatedEvent(name string, capture bool) (domEvent string, logicalEvent string) {
	if !capture {
		switch name {
		case "focus":
			return "focusin", "focus"
		case "blur":
			return "focusout", "blur"
		}
	}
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
	if existing := el.Get(evExpandoProp); existing.Type() == js.TypeNumber {
		id := uint32(existing.Int())
		if slot, ok := em.slots[id]; ok {
			em.mu.Unlock()
			return id, slot
		}
	}
	em.nextID++
	id := em.nextID
	slot := &elementEventSlot{el: el}
	em.slots[id] = slot
	em.mu.Unlock()

	el.Set(evExpandoProp, id)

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

	// Direct listeners are used only for passive listeners and enter/leave events
	// whose semantics differ from capture delegation. Non-bubbling events use
	// capture-phase delegation on document matching only at target.
	if isDirectOnlyEvent(h.Event) || h.Passive {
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
	if !capture {
		switch domEvent {
		case "focusin":
			logicalEvent = "focus"
		case "focusout":
			logicalEvent = "blur"
		}
	}

	target := ev.Get("target")
	if target.IsUndefined() || target.IsNull() {
		return
	}

	// Capture-phase dispatch walks from root down to target.
	if capture {
		nonBubbling := isNonBubblingDelegatedEvent(logicalEvent)
		var idBuf [16]uint32
		ids := idBuf[:0]
		targetHasSlot := false
		first := true
		for cur := target; !cur.IsUndefined() && !cur.IsNull(); cur = cur.Get("parentNode") {
			if v := cur.Get(evExpandoProp); v.Type() == js.TypeNumber {
				if first {
					targetHasSlot = true
				}
				ids = append(ids, uint32(v.Int()))
			}
			first = false
		}
		stopped := false
		for i := len(ids) - 1; i >= 0 && !stopped; i-- {
			isTarget := i == 0 && targetHasSlot
			em.dispatchOnSlot(ids[i], logicalEvent, true, nonBubbling && isTarget, ev, target, &stopped)
		}
		return
	}

	// Bubbling-phase dispatch walks from target up via parentNode.
	stopped := false
	for cur := target; !cur.IsUndefined() && !cur.IsNull() && !stopped; cur = cur.Get("parentNode") {
		v := cur.Get(evExpandoProp)
		if v.Type() != js.TypeNumber {
			continue
		}
		id := uint32(v.Int())
		em.dispatchOnSlot(id, logicalEvent, false, false, ev, target, &stopped)
	}
}

func (em *eventManager) dispatchOnSlot(id uint32, logicalEvent string, capture, allowNonCaptureAtTarget bool, ev, target js.Value, stopped *bool) {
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
	)
	var matched []*eventEntry
	for _, e := range slot.entries {
		if e.handler.Event == logicalEvent && (e.handler.Capture == capture || allowNonCaptureAtTarget) {
			matched = append(matched, e)
		}
	}
	em.mu.Unlock()

	if !capture && slotEl.Equal(target) {
		switch logicalEvent {
		case "input":
			if onInput != nil {
				onInput(slotEl)
			}
		case "change":
			if onChange != nil {
				onChange(slotEl)
			}
		case "compositionstart":
			if onCompStart != nil {
				onCompStart()
			}
		case "compositionend":
			if onCompEnd != nil {
				onCompEnd(slotEl)
			}
		}
	}

	for _, e := range matched {
		em.invokeEntry(e, ev, target, stopped)
		if *stopped {
			break
		}
	}
}

func (em *eventManager) invokeEntry(e *eventEntry, ev, target js.Value, stopped *bool) {
	if e.handler.Prevent {
		ev.Call("preventDefault")
	}
	if e.handler.Stop {
		ev.Call("stopPropagation")
		*stopped = true
	}

	data := snapshotEventData(ev, target, stopped)

	if e.handler.Debounce > 0 {
		delay := e.handler.Debounce
		e.mu.Lock()
		if e.timer != nil {
			e.timer.Stop()
		}
		e.timer = time.AfterFunc(delay, func() {
			em.execUserHandler(e, data)
		})
		e.mu.Unlock()
		return
	}

	if e.handler.Throttle > 0 {
		interval := e.handler.Throttle
		now := time.Now()
		e.mu.Lock()
		if !e.throttled && (e.lastRun.IsZero() || now.Sub(e.lastRun) >= interval) {
			e.lastRun = now
			e.mu.Unlock()
			em.execUserHandlerSync(e, data)
			return
		}
		if !e.throttled {
			e.throttled = true
			rem := interval - now.Sub(e.lastRun)
			if rem < 0 {
				rem = interval
			}
			e.timer = time.AfterFunc(rem, func() {
				e.mu.Lock()
				e.throttled = false
				e.lastRun = time.Now()
				e.mu.Unlock()
				em.execUserHandler(e, data)
			})
		}
		e.mu.Unlock()
		return
	}

	em.execUserHandlerSync(e, data)
}

func (em *eventManager) execUserHandlerSync(e *eventEntry, data view.EventData) {
	devhook.EnterEventDispatch()
	defer devhook.LeaveEventDispatch()
	em.execUserHandler(e, data)
}

func (em *eventManager) execUserHandler(e *eventEntry, data view.EventData) {
	if e.owner != nil && e.owner.Disposed() {
		return
	}
	em.rt.rxRT.Batch(func() {
		defer func() {
			if r := recover(); r != nil {
				pe := recoverToPanicError(r)
				if e.owner != nil && e.owner.ReportError(pe) {
					return
				}
				em.rt.reportError(e.ctx, pe)
			}
		}()
		e.handler.Fn(data)
	})
}

func snapshotEventData(ev, target js.Value, stopped *bool) view.EventData {
	d := view.EventData{
		Value:            jsString(target.Get("value")),
		Checked:          jsBool(target.Get("checked")),
		Key:              jsString(ev.Get("key")),
		Code:             jsString(ev.Get("code")),
		CtrlKey:          jsBool(ev.Get("ctrlKey")),
		MetaKey:          jsBool(ev.Get("metaKey")),
		ShiftKey:         jsBool(ev.Get("shiftKey")),
		AltKey:           jsBool(ev.Get("altKey")),
		Button:           jsInt(ev.Get("button")),
		ClientX:          jsFloat(ev.Get("clientX")),
		ClientY:          jsFloat(ev.Get("clientY")),
		DefaultPrevented: jsBool(ev.Get("defaultPrevented")),
		RawVal:           ev,
	}
	d.PreventFn = func() {
		d.DefaultPrevented = true
		ev.Call("preventDefault")
	}
	d.StopFn = func() {
		*stopped = true
		ev.Call("stopPropagation")
	}
	return d
}

func jsString(v js.Value) string {
	if v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}

func jsBool(v js.Value) bool {
	if v.Type() == js.TypeBoolean {
		return v.Bool()
	}
	return false
}

func jsInt(v js.Value) int {
	if v.Type() == js.TypeNumber {
		return v.Int()
	}
	return 0
}

func jsFloat(v js.Value) float64 {
	if v.Type() == js.TypeNumber {
		return v.Float()
	}
	return 0
}
