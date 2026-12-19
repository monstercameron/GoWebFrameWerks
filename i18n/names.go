// This file holds reads whose shape is fixed by docs/api-naming.md: a tracked
// read takes the *rx.Track first and returns the plain value.

package i18n

import "github.com/monstercameron/GoWebFrameWerks/rx"

// IsLoading reports whether a catalog is being loaded.
func (lc *LazyCatalog) IsLoading(t *rx.Track) bool {
	return lc.loadingGetter()(t)
}
