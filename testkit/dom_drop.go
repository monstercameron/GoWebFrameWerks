//go:build !js || !wasm

package testkit

import (
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// transferFiles marks a drop or paste payload on its way through dispatchEvent,
// which turns it into the event's RawVal once the target element is known.
type transferFiles []device.File

// DropFiles simulates the user dropping files on the element: it dispatches a
// drop event whose FilesCount is len(files) and whose payload device.FilesFromDrop
// returns in the same order. The files are not copied beyond the slice header, as
// the browser hands out references. It reports whether a handler called
// PreventDefault. Files should come from device.NewMemoryFile. A disabled
// element ignores the drop, as the browser does.
func (e *TestEl) DropFiles(files ...device.File) bool {
	e.t.Helper()
	e.mustExist("DropFiles")
	return e.dispatchTransfer("drop", files)
}

// PasteFiles is DropFiles for a paste event, whose files device.FilesFromDrop
// reads from the clipboard payload.
func (e *TestEl) PasteFiles(files ...device.File) bool {
	e.t.Helper()
	e.mustExist("PasteFiles")
	return e.dispatchTransfer("paste", files)
}

// DropEffect returns what a handler last passed to h.Event.SetDropEffect, or ""
// when none did.
func (d *TestDOM) DropEffect() h.DropEffect {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return h.DropEffect(d.dropEffect)
}

func (d *TestDOM) setDropEffect(effect string) {
	d.mu.Lock()
	d.dropEffect = effect
	d.mu.Unlock()
}

func (e *TestEl) dispatchTransfer(name string, files []device.File) bool {
	e.dom.mu.RLock()
	disabled := disabledLocked(e.node)
	e.dom.mu.RUnlock()
	if disabled {
		return false
	}
	selection := make(transferFiles, len(files))
	copy(selection, files)
	prevented := e.dispatchEvent(name, view.EventData{FilesCount: len(selection), RawVal: selection})
	e.dom.Flush()
	return prevented
}
