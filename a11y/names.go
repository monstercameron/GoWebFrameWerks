// This file holds reads whose shape is fixed by docs/api-naming.md: a tracked
// read takes the *rx.Track first and returns the plain value.

package a11y

import "github.com/monstercameron/GoWebFrameWerks/rx"

// IsExpanded reports whether the panel at idx is expanded.
func (a *Accordion) IsExpanded(t *rx.Track, idx int) bool {
	return a.isOpenGetter(idx)(t)
}

// IsOpen reports whether the calendar popup is open.
func (dp *DatePicker) IsOpen(t *rx.Track) bool {
	return dp.openGetter()(t)
}

// IsOpen reports whether the context menu is open.
func (cm *ContextMenu) IsOpen(t *rx.Track) bool {
	return cm.openGetter()(t)
}

// IsOpen reports whether the dialog is open. OpenSignal returns the writable signal.
func (d *Dialog) IsOpen(t *rx.Track) bool {
	return d.OpenSignal().Get(t)
}

// IsOpen reports whether the drawer is open. OpenSignal returns the writable signal.
func (d *Drawer) IsOpen(t *rx.Track) bool {
	return d.OpenSignal().Get(t)
}

// IsOpen reports whether the menu is open. OpenSignal returns the writable signal.
func (m *Menu) IsOpen(t *rx.Track) bool {
	return m.OpenSignal().Get(t)
}

// IsOpen reports whether the popup is open. OpenSignal returns the writable signal.
func (c *Combobox) IsOpen(t *rx.Track) bool {
	return c.OpenSignal().Get(t)
}

// IsOpen reports whether the tooltip is shown. OpenSignal returns the writable signal.
func (tp *Tooltip) IsOpen(t *rx.Track) bool {
	return tp.OpenSignal().Get(t)
}
