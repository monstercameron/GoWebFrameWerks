//go:build js && wasm

package app

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

const evExpandoProp = "__fwEv"

var nextEventManagerID atomic.Uint64

type delegatedKey struct {
	domEvent string
	capture  bool
}

type eventEntry struct {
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
	slot := &elementEventSlot{el: el}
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
	owner, _ := rx.OwnerFromContext(ctx)
	em.attachDirect(ctx, owner, target, gh.Handler)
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

	// Capture-phase dispatch walks from root down to target.
	if capture {
		nonBubbling := isNonBubblingDelegatedEvent(logicalEvent)
		var idBuf [16]uint32
		ids := idBuf[:0]
		targetHasSlot := false
		first := true
		for cur := target; !cur.IsUndefined() && !cur.IsNull(); cur = cur.Get("parentNode") {
			if v := cur.Get(em.expandoProp); v.Type() == js.TypeNumber {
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
			em.dispatchOnSlot(ids[i], domEvent, logicalEvent, true, nonBubbling && isTarget, ev, target, &stopped)
		}
		return
	}

	// Bubbling-phase dispatch snapshots the propagation path before invoking
	// any handlers so removing an element during dispatch does not cut off
	// bubbling to ancestor handlers (matching the DOM Events composed path).
	var idBuf [16]uint32
	ids := idBuf[:0]
	for cur := target; !cur.IsUndefined() && !cur.IsNull(); cur = cur.Get("parentNode") {
		if v := cur.Get(em.expandoProp); v.Type() == js.TypeNumber {
			ids = append(ids, uint32(v.Int()))
		}
	}
	stopped := false
	for _, id := range ids {
		em.dispatchOnSlot(id, domEvent, logicalEvent, false, false, ev, target, &stopped)
		if stopped {
			break
		}
	}
}

func callBindElCallback(fn func(js.Value), el js.Value) {
	jsutil.EnterEventDispatch()
	defer jsutil.ExitEventDispatch()
	if devhook.Enabled {
		devhook.EnterEventDispatch()
		defer devhook.LeaveEventDispatch()
	}
	fn(el)
}

func callBindVoidCallback(fn func()) {
	jsutil.EnterEventDispatch()
	defer jsutil.ExitEventDispatch()
	if devhook.Enabled {
		devhook.EnterEventDispatch()
		defer devhook.LeaveEventDispatch()
	}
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
				callBindElCallback(onInput, slotEl)
			}
		case "change":
			if onChange != nil {
				callBindElCallback(onChange, slotEl)
			}
		case "compositionstart":
			if onCompStart != nil {
				callBindVoidCallback(onCompStart)
			}
		case "compositionend":
			if onCompEnd != nil {
				callBindElCallback(onCompEnd, slotEl)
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
		e.pendingData = data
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
				trailing := e.pendingData
				e.pendingData = view.EventData{}
				e.mu.Unlock()
				em.execUserHandler(e, trailing)
			})
		}
		e.mu.Unlock()
		return
	}

	em.execUserHandlerSync(e, data)
}

func (em *eventManager) execUserHandlerSync(e *eventEntry, data view.EventData) {
	jsutil.EnterEventDispatch()
	defer jsutil.ExitEventDispatch()
	if devhook.Enabled {
		devhook.EnterEventDispatch()
		defer devhook.LeaveEventDispatch()
	}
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
	evType := jsString(ev.Get("type"))
	d := view.EventData{
		Type:             evType,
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

	// Populate specialized properties strictly by event family so common
	// keyboard/input events avoid extra JS interop crossings.
	switch {
	case evType == "click" || evType == "dblclick" || evType == "auxclick" || evType == "contextmenu" ||
		strings.HasPrefix(evType, "mouse"):
		snapshotMouseFields(&d, ev)

	case strings.HasPrefix(evType, "pointer") || evType == "gotpointercapture" || evType == "lostpointercapture":
		snapshotMouseFields(&d, ev)
		d.PointerID = jsInt(ev.Get("pointerId"))
		d.PointerType = jsString(ev.Get("pointerType"))
		d.Pressure = jsFloat(ev.Get("pressure"))

	case evType == "wheel":
		snapshotMouseFields(&d, ev)
		d.DeltaX = jsFloat(ev.Get("deltaX"))
		d.DeltaY = jsFloat(ev.Get("deltaY"))
		d.DeltaZ = jsFloat(ev.Get("deltaZ"))
		d.DeltaMode = jsInt(ev.Get("deltaMode"))

	case strings.HasPrefix(evType, "key"):
		d.Repeat = jsBool(ev.Get("repeat"))
		d.IsComposing = jsBool(ev.Get("isComposing"))

	case evType == "input" || evType == "beforeinput" || strings.HasPrefix(evType, "composition"):
		d.IsComposing = jsBool(ev.Get("isComposing"))

	case evType == "change":
		d.FilesCount = jsFilesCount(target.Get("files"))

	case strings.HasPrefix(evType, "touch"):
		if touches := ev.Get("touches"); !touches.IsUndefined() && !touches.IsNull() {
			d.TouchCount = jsInt(touches.Get("length"))
		}

	case evType == "paste" || evType == "copy" || evType == "cut":
		if cd := ev.Get("clipboardData"); !cd.IsUndefined() && !cd.IsNull() {
			d.DataText = jsPlainTextData(cd)
			d.FilesCount = jsFilesCount(cd.Get("files"))
		}

	case evType == "drop" || strings.HasPrefix(evType, "drag"):
		snapshotMouseFields(&d, ev)
		if dt := ev.Get("dataTransfer"); !dt.IsUndefined() && !dt.IsNull() {
			d.DataText = jsPlainTextData(dt)
			d.FilesCount = jsFilesCount(dt.Get("files"))
		}

	case evType == "scroll" || evType == "scrollend":
		top := target.Get("scrollTop")
		left := target.Get("scrollLeft")
		if top.Type() != js.TypeNumber && left.Type() != js.TypeNumber {
			if se := target.Get("scrollingElement"); !se.IsUndefined() && !se.IsNull() {
				top = se.Get("scrollTop")
				left = se.Get("scrollLeft")
			}
		}
		d.ScrollTop = jsFloat(top)
		d.ScrollLeft = jsFloat(left)

	case strings.HasPrefix(evType, "transition"):
		d.PropertyName = jsString(ev.Get("propertyName"))

	case strings.HasPrefix(evType, "animation"):
		d.AnimationName = jsString(ev.Get("animationName"))
	}

	d.PreventFn = func() {
		if !ev.IsUndefined() && !ev.IsNull() {
			ev.Call("preventDefault")
		}
	}
	d.StopFn = func() {
		*stopped = true
		if !ev.IsUndefined() && !ev.IsNull() {
			ev.Call("stopPropagation")
		}
	}
	return d
}

func snapshotMouseFields(d *view.EventData, ev js.Value) {
	d.Buttons = jsInt(ev.Get("buttons"))
	d.Detail = jsInt(ev.Get("detail"))
	d.PageX = jsFloat(ev.Get("pageX"))
	d.PageY = jsFloat(ev.Get("pageY"))
	d.ScreenX = jsFloat(ev.Get("screenX"))
	d.ScreenY = jsFloat(ev.Get("screenY"))
	d.OffsetX = jsFloat(ev.Get("offsetX"))
	d.OffsetY = jsFloat(ev.Get("offsetY"))
	d.MovementX = jsFloat(ev.Get("movementX"))
	d.MovementY = jsFloat(ev.Get("movementY"))
}

func jsPlainTextData(transfer js.Value) string {
	if transfer.Get("getData").Type() != js.TypeFunction {
		return ""
	}
	return jsString(transfer.Call("getData", "text/plain"))
}

func jsFilesCount(files js.Value) int {
	if files.IsUndefined() || files.IsNull() {
		return 0
	}
	return jsInt(files.Get("length"))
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
