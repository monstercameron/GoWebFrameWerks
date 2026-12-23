//go:build !js || !wasm

package testkit

import (
	"context"
	"slices"

	"strings"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

type headlessHandle struct {
	dom *TestDOM
	el  *domNode
}

func (h *headlessHandle) Focus() {
	if h == nil || h.dom == nil {
		return
	}
	h.dom.mu.Lock()
	h.dom.focused = h.el
	h.dom.mu.Unlock()
}

func (h *headlessHandle) Blur() {
	if h == nil || h.dom == nil {
		return
	}
	h.dom.mu.Lock()
	if h.dom.focused == h.el {
		h.dom.focused = nil
	}
	h.dom.mu.Unlock()
}

func (h *headlessHandle) ScrollIntoView(_ view.ScrollOpts) {}

// ScrollTop returns the element's configured vertical scroll offset.
func (h *headlessHandle) ScrollTop() float64 {
	if h == nil || h.dom == nil || h.el == nil {
		return 0
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	return h.el.scrollTop
}

// ClientHeight returns the element's configured visible height.
func (h *headlessHandle) ClientHeight() float64 {
	if h == nil || h.dom == nil || h.el == nil {
		return 0
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	return h.el.clientHeight
}

// ScrollHeight returns the element's configured total content height.
func (h *headlessHandle) ScrollHeight() float64 {
	if h == nil || h.dom == nil || h.el == nil {
		return 0
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	return h.el.scrollHeight
}

// SetScrollTop changes only the element's configured vertical scroll offset.
func (h *headlessHandle) SetScrollTop(top float64) {
	if h == nil || h.dom == nil || h.el == nil {
		return
	}
	h.dom.mu.Lock()
	h.el.scrollTop = top
	h.dom.mu.Unlock()
}

func (h *headlessHandle) ShowModal() {
	if h == nil || h.dom == nil || h.el == nil {
		return
	}
	h.dom.mu.Lock()
	if h.el.bools == nil {
		h.el.bools = make(map[string]bool)
	}
	h.el.bools["open"] = true
	h.dom.mu.Unlock()
}

func (h *headlessHandle) Close() {
	if h == nil || h.dom == nil || h.el == nil {
		return
	}
	h.dom.mu.Lock()
	delete(h.el.bools, "open")
	h.dom.mu.Unlock()
}

func (h *headlessHandle) Select() {}

func (h *headlessHandle) BoundingRect() view.Rect { return view.Rect{} }

func (h *headlessHandle) IsConnected() bool {
	if h == nil || h.dom == nil || h.el == nil {
		return false
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	for cur := h.el; cur != nil; cur = cur.parent {
		if cur == h.dom.root {
			return true
		}
	}
	return false
}

func (h *headlessHandle) RawJS() (any, bool) { return nil, false }

// SetPointerCapture records pointerID as captured by a connected element. Like
// the browser, a detached element cannot take capture.
func (h *headlessHandle) SetPointerCapture(pointerID int) bool {
	if !h.IsConnected() {
		return false
	}
	h.dom.mu.Lock()
	defer h.dom.mu.Unlock()
	if h.dom.captures == nil {
		h.dom.captures = make(map[int]*domNode)
	}
	h.dom.captures[pointerID] = h.el
	return true
}

// ReleasePointerCapture drops capture for pointerID if this element holds it.
func (h *headlessHandle) ReleasePointerCapture(pointerID int) {
	if h == nil || h.dom == nil || h.el == nil {
		return
	}
	h.dom.mu.Lock()
	defer h.dom.mu.Unlock()
	if h.dom.captures[pointerID] == h.el {
		delete(h.dom.captures, pointerID)
	}
}

// HasPointerCapture reports whether this connected element holds capture for pointerID.
func (h *headlessHandle) HasPointerCapture(pointerID int) bool {
	if !h.IsConnected() {
		return false
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	return h.dom.captures[pointerID] == h.el
}

var (
	_ view.DOMQueryHandle       = (*headlessHandle)(nil)
	_ view.PointerCaptureHandle = (*headlessHandle)(nil)
	_ view.ScrollHandle         = (*headlessHandle)(nil)
)

func nodeHandle(d *TestDOM, n *domNode) view.ElementHandle {
	if n == nil {
		return nil
	}
	if n.handle != nil {
		return n.handle
	}
	return &headlessHandle{dom: d, el: n}
}

func (h *headlessHandle) AddClass(classes ...string) {
	if h == nil || h.dom == nil || h.el == nil || len(classes) == 0 {
		return
	}
	h.dom.mu.Lock()
	for _, raw := range classes {
		for _, c := range strings.Fields(raw) {
			if c != "" && !slices.Contains(h.el.classes, c) {
				h.el.classes = append(h.el.classes, c)
			}
		}
	}
	h.dom.mu.Unlock()
}

func (h *headlessHandle) RemoveClass(classes ...string) {
	if h == nil || h.dom == nil || h.el == nil || len(classes) == 0 {
		return
	}
	h.dom.mu.Lock()
	for _, raw := range classes {
		for _, c := range strings.Fields(raw) {
			if c != "" {
				h.el.classes = slices.DeleteFunc(h.el.classes, func(x string) bool { return x == c })
			}
		}
	}
	h.dom.mu.Unlock()
}

func (h *headlessHandle) ToggleClass(class string) {
	if h == nil || h.dom == nil || h.el == nil || class == "" {
		return
	}
	h.dom.mu.Lock()
	if slices.Contains(h.el.classes, class) {
		h.el.classes = slices.DeleteFunc(h.el.classes, func(x string) bool { return x == class })
	} else {
		h.el.classes = append(h.el.classes, class)
	}
	h.dom.mu.Unlock()
}

func (h *headlessHandle) HasClass(class string) bool {
	if h == nil || h.dom == nil || h.el == nil || class == "" {
		return false
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	return slices.Contains(h.el.classes, class)
}

func (h *headlessHandle) GetAttr(name string) (string, bool) {
	if h == nil || h.dom == nil || h.el == nil || name == "" {
		return "", false
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	if strings.EqualFold(name, "class") {
		if len(h.el.classes) == 0 {
			return "", false
		}
		return strings.Join(h.el.classes, " "), true
	}
	if k, ok := foldKey(h.el.attrs, name); ok {
		return h.el.attrs[k], true
	}
	if _, ok := foldKey(h.el.bools, name); ok {
		return "", true
	}
	return "", false
}

func (h *headlessHandle) SetAttr(name, value string) {
	if h == nil || h.dom == nil || h.el == nil || name == "" {
		return
	}
	h.dom.mu.Lock()
	if h.el.attrs == nil {
		h.el.attrs = make(map[string]string)
	}
	if strings.EqualFold(name, "class") {
		h.el.classes = nil
		for _, c := range strings.Fields(value) {
			if c != "" && !slices.Contains(h.el.classes, c) {
				h.el.classes = append(h.el.classes, c)
			}
		}
	} else {
		h.el.putAttr(name, value)
		if name == "value" {
			h.el.value = value
			h.el.hasValue = true
			h.el.selSet = false
		}
	}
	h.dom.mu.Unlock()
}

func (h *headlessHandle) Dataset() map[string]string {
	if h == nil || h.dom == nil || h.el == nil {
		return nil
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	return nodeDatasetLocked(h.el)
}

func nodeDatasetLocked(n *domNode) map[string]string {
	if n == nil || len(n.attrs) == 0 {
		return nil
	}
	var out map[string]string
	for k, v := range n.attrs {
		if strings.HasPrefix(k, "data-") {
			if out == nil {
				out = make(map[string]string, 4)
			}
			out[strings.TrimPrefix(k, "data-")] = v
		}
	}
	return out
}

func (h *headlessHandle) Closest(selector string) view.ElementHandle {
	if h == nil || h.dom == nil || h.el == nil || selector == "" {
		return nil
	}
	if !h.dom.requireSupportedSelector("ElRef.Closest", selector) {
		return nil
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	for cur := h.el; cur != nil; cur = cur.parent {
		if cur.kind == kindElement && matchSelectorOrRole(cur, selector) {
			return nodeHandle(h.dom, cur)
		}
	}
	return nil
}

func (h *headlessHandle) Matches(selector string) bool {
	if h == nil || h.dom == nil || h.el == nil || selector == "" {
		return false
	}
	if !h.dom.requireSupportedSelector("ElRef.Matches", selector) {
		return false
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	return h.el.kind == kindElement && matchSelectorOrRole(h.el, selector)
}

func (h *headlessHandle) Find(selector string) view.ElementHandle {
	if h == nil || h.dom == nil || h.el == nil || selector == "" {
		return nil
	}
	if !h.dom.requireSupportedSelector("ElRef.Find", selector) {
		return nil
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	for _, c := range h.el.children {
		if found := findNodeDFS(c, func(n *domNode) bool {
			return n.kind == kindElement && matchSelectorOrRole(n, selector)
		}); found != nil {
			return nodeHandle(h.dom, found)
		}
	}
	return nil
}

func (h *headlessHandle) FindAll(selector string) []view.ElementHandle {
	if h == nil || h.dom == nil || h.el == nil || selector == "" {
		return nil
	}
	if !h.dom.requireSupportedSelector("ElRef.FindAll", selector) {
		return nil
	}
	h.dom.mu.RLock()
	defer h.dom.mu.RUnlock()
	var matches []*domNode
	for _, c := range h.el.children {
		collectNodesDFS(c, func(n *domNode) bool {
			return n.kind == kindElement && matchSelectorOrRole(n, selector)
		}, &matches)
	}
	if len(matches) == 0 {
		return nil
	}
	out := make([]view.ElementHandle, len(matches))
	for i, m := range matches {
		out[i] = nodeHandle(h.dom, m)
	}
	return out
}

type testkitEventTarget struct {
	dom *TestDOM
	el  *domNode
	// files is the drop or paste payload, read by device.FilesFromDrop.
	files []device.File
}

// EventFileList reports the files a DropFiles, PasteFiles or SelectFiles event
// carries, in order, for h.Event.Files.
func (t testkitEventTarget) EventFileList() []view.EventFileData {
	if len(t.files) == 0 {
		return nil
	}
	out := make([]view.EventFileData, len(t.files))
	for i, f := range t.files {
		// Native memory files never fail to read.
		data, _ := f.Bytes(context.Background())
		out[i] = view.EventFileData{Name: f.Name, Type: f.Type, Size: f.Size, LastModified: f.LastModified, Data: data}
	}
	return out
}

func (t testkitEventTarget) EventDataset() map[string]string {
	if t.dom == nil || t.el == nil {
		return nil
	}
	t.dom.mu.RLock()
	defer t.dom.mu.RUnlock()
	return nodeDatasetLocked(t.el)
}

var (
	_ view.DatasetProvider    = testkitEventTarget{}
	_ view.EventFilesProvider = testkitEventTarget{}
)

func (h *headlessHandle) AddListener(event string, fn func(view.EventData), capture bool) func() {
	if h == nil || h.dom == nil || h.el == nil || event == "" || fn == nil {
		return func() {}
	}
	ev := strings.ToLower(event)
	id := h.dom.nextID.Add(1)
	hnd := view.EventHandler{
		Event:   ev,
		Capture: capture,
		Fn: func(d view.EventData) {
			fn(d)
		},
	}
	h.dom.mu.Lock()
	if h.el.events == nil {
		h.el.events = make(map[string][]view.EventHandler)
	}
	idx := len(h.el.events[ev])
	h.el.events[ev] = append(h.el.events[ev], hnd)
	if h.dom.removableListeners == nil {
		h.dom.removableListeners = make(map[uint64]removableListenerRef)
	}
	h.dom.removableListeners[id] = removableListenerRef{node: h.el, event: ev, fnIdx: idx}
	h.dom.mu.Unlock()
	return h.dom.makeListenerRemover(id)
}

func (h *headlessHandle) AddDelegatedListener(event, selector string, fn func(view.EventData, view.ElementHandle)) func() {
	if h == nil || h.dom == nil || h.el == nil || event == "" || selector == "" || fn == nil {
		return func() {}
	}
	if !h.dom.requireSupportedSelector("delegated listener", selector) {
		return func() {}
	}
	container := h.el
	dom := h.dom
	return h.AddListener(event, func(d view.EventData) {
		var target *domNode
		if tet, ok := d.RawVal.(testkitEventTarget); ok && tet.el != nil {
			target = tet.el
		} else {
			return
		}
		dom.mu.RLock()
		var matched *domNode
		for cur := target; cur != nil; cur = cur.parent {
			if cur.kind == kindElement && matchSelectorOrRole(cur, selector) {
				matched = cur
				break
			}
			if cur == container {
				break
			}
		}
		dom.mu.RUnlock()
		if matched != nil {
			fn(d, nodeHandle(dom, matched))
		}
	}, false)
}

type removableListenerRef struct {
	node  *domNode
	event string
	fnIdx int
}

func (d *TestDOM) makeListenerRemover(id uint64) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			d.mu.Lock()
			ref, ok := d.removableListeners[id]
			if ok {
				delete(d.removableListeners, id)
				if ref.node != nil && ref.fnIdx >= 0 && ref.fnIdx < len(ref.node.events[ref.event]) {
					// Zero out Fn in-place so sibling indices remain valid.
					ref.node.events[ref.event][ref.fnIdx].Fn = nil
				}
			}
			d.mu.Unlock()
		})
	}
}
