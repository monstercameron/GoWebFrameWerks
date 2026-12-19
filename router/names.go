// This file holds reads whose shape is fixed by docs/api-naming.md: a tracked
// read takes the *rx.Track first and returns the plain value.

package router

import "github.com/monstercameron/GoWebFrameWerks/rx"

// NavTiming returns the most recently recorded navigation timing and
// subscribes t to later navigations.
func (c *Context) NavTiming(t *rx.Track) NavTiming {
	return lastNavTiming(c, t)
}
