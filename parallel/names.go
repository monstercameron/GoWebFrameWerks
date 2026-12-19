// This file holds reads whose shape is fixed by docs/api-naming.md: a tracked
// read takes the *rx.Track first and returns the plain value.

package parallel

import "github.com/monstercameron/GoWebFrameWerks/rx"

// IsFallback reports whether the pool is running tasks on the fallback path.
func (p *Pool) IsFallback(t *rx.Track) bool {
	return p.fallbackSignalGetter()(t)
}
