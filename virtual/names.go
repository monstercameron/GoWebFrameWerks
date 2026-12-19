// This file holds reads whose shape is fixed by docs/api-naming.md: a tracked
// read takes the *rx.Track first and returns the plain value.

package virtual

import "github.com/monstercameron/GoWebFrameWerks/rx"

// IsSortDesc reports whether the active sort is descending.
func (dg *DataGrid[K, T]) IsSortDesc(t *rx.Track) bool {
	return dg.sortDescGetter()(t)
}
