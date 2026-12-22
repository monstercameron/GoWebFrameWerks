//go:build js && wasm && fwdev

package devtools

import (
	"context"
	"syscall/js"
	"time"
)

func (ov *devOverlay) addListener(target js.Value, event string, handler func(this js.Value, args []js.Value) any) {
	if !isJSObject(target) || target.Get("addEventListener").Type() != js.TypeFunction {
		return
	}
	fn := js.FuncOf(handler)
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		fn.Release()
		return
	}
	ov.listeners = append(ov.listeners, domListener{
		target: target,
		event:  event,
		fn:     fn,
	})
	ov.mu.Unlock()
	safeCall(target, "addEventListener", event, fn)
}

func (ov *devOverlay) addStoreListener(target js.Value, event string, handler func(this js.Value, args []js.Value) any) {
	if !isJSObject(target) || target.Get("addEventListener").Type() != js.TypeFunction {
		return
	}
	fn := js.FuncOf(handler)
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		fn.Release()
		return
	}
	ov.storeListeners = append(ov.storeListeners, domListener{
		target: target,
		event:  event,
		fn:     fn,
	})
	ov.mu.Unlock()
	safeCall(target, "addEventListener", event, fn)
}

func (ov *devOverlay) clearStoreListeners() {
	ov.mu.Lock()
	listeners := ov.storeListeners
	ov.storeListeners = nil
	ov.mu.Unlock()
	for _, l := range listeners {
		safeCall(l.target, "removeEventListener", l.event, l.fn)
		l.fn.Release()
	}
}

func (ov *devOverlay) toggleVisible() bool {
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		return false
	}
	ov.visible = !ov.visible
	vis := ov.visible
	root := ov.rootEl
	ov.mu.Unlock()

	if vis {
		setStyleProp(root, "display", "flex")
		ov.render()
	} else {
		ov.outline.clearHighlight()
		setStyleProp(root, "display", "none")
	}
	return vis
}

func (ov *devOverlay) setVisible(vis bool) {
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		return
	}
	ov.visible = vis
	root := ov.rootEl
	ov.mu.Unlock()

	if vis {
		setStyleProp(root, "display", "flex")
		ov.render()
	} else {
		ov.outline.clearHighlight()
		setStyleProp(root, "display", "none")
	}
}

func (ov *devOverlay) toggleCollapsed() {
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		return
	}
	ov.collapsed = !ov.collapsed
	collapsed := ov.collapsed
	body := ov.bodyEl
	btn := ov.collapseB
	ov.mu.Unlock()

	if collapsed {
		setStyleProp(body, "display", "none")
		btn.Set("textContent", "+")
	} else {
		setStyleProp(body, "display", "flex")
		btn.Set("textContent", "−")
		ov.render()
	}
}

func (ov *devOverlay) setTab(tab string) {
	ov.mu.Lock()
	if ov.closed {
		ov.mu.Unlock()
		return
	}
	ov.activeTab = tab
	ov.collapsed = false
	body := ov.bodyEl
	btn := ov.collapseB
	ov.mu.Unlock()

	setStyleProp(body, "display", "flex")
	btn.Set("textContent", "−")
	ov.render()
}

func (ov *devOverlay) runLoop(ctx context.Context) {
	ticker := time.NewTicker(overlayRefreshInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			ov.cleanup()
			return
		case <-ticker.C:
			ov.mu.Lock()
			shouldRender := !ov.closed && ov.visible && !ov.collapsed
			ov.mu.Unlock()
			if shouldRender {
				ov.refresh()
			}
		}
	}
}
