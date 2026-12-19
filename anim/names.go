// This file holds reads whose shape is fixed by docs/api-naming.md: a tracked
// read takes the *rx.Track first and returns the plain value.

package anim

import "github.com/monstercameron/GoWebFrameWerks/rx"

// IsDragging reports whether a drag is in progress.
func (d *DragSpring) IsDragging(t *rx.Track) bool {
	return d.draggingGetter()(t)
}

// IsSettled reports whether the spring is at rest.
func (d *DragSpring) IsSettled(t *rx.Track) bool {
	return d.settledGetter()(t)
}
