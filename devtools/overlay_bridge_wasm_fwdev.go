//go:build js && wasm && fwdev

package devtools

import (
	"context"
	"syscall/js"
)

func (s *wasmSession) installOverlayBridge(sessionCtx context.Context) {
	overlayMu.Lock()
	sessionHotkey = true
	overlayMu.Unlock()

	setOverlayToggleHook(func(enabled bool) {
		if s.isClosed() {
			return
		}
		if enabled {
			overlayMu.Lock()
			ov := activeOverlay
			overlayMu.Unlock()
			if ov == nil || ov.isClosed() {
				MountOverlay(sessionCtx)
				s.mu.Lock()
				s.overlayOwned = true
				s.mu.Unlock()
			} else {
				ov.setVisible(true)
			}
			return
		}
		overlayMu.Lock()
		ov := activeOverlay
		overlayMu.Unlock()
		if ov != nil {
			ov.setVisible(false)
		}
	})

	if isJSObject(s.win) && s.win.Get("addEventListener").Type() == js.TypeFunction {
		hotkeyFn := js.FuncOf(func(_ js.Value, args []js.Value) any {
			if s.isClosed() || len(args) == 0 {
				return nil
			}
			if isOverlayShortcut(args[0]) {
				safeCall(args[0], "preventDefault")
				shown := toggleOverlayForSession(sessionCtx)
				s.mu.Lock()
				if shown {
					s.overlayOwned = true
				}
				s.mu.Unlock()
			}
			return nil
		})
		s.mu.Lock()
		s.hotkeyFn = hotkeyFn
		s.hasHotkey = true
		s.mu.Unlock()
		safeCall(s.win, "addEventListener", "keydown", hotkeyFn)
	}

	if OverlayEnabled() {
		MountOverlay(sessionCtx)
		s.mu.Lock()
		s.overlayOwned = true
		s.mu.Unlock()
	}
}

func (s *wasmSession) cleanupOverlayBridge() {
	s.mu.Lock()
	hasHK := s.hasHotkey
	hkFn := s.hotkeyFn
	s.hasHotkey = false
	s.hotkeyFn = js.Func{}
	win := s.win
	owned := s.overlayOwned
	s.overlayOwned = false
	s.mu.Unlock()

	if hasHK {
		safeCall(win, "removeEventListener", "keydown", hkFn)
		hkFn.Release()
	}

	overlayMu.Lock()
	sessionHotkey = false
	overlayMu.Unlock()

	if owned {
		unmountActiveOverlay()
	}
}

func isOverlayShortcut(ev js.Value) bool {
	if !isJSObject(ev) {
		return false
	}
	if !ev.Get("ctrlKey").Truthy() || !ev.Get("shiftKey").Truthy() {
		return false
	}
	k := jsStr(ev.Get("key"))
	return k == "D" || k == "d"
}

func (ov *devOverlay) isClosed() bool {
	ov.mu.Lock()
	c := ov.closed
	ov.mu.Unlock()
	return c
}
