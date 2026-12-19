// This file holds reads whose shape is fixed by docs/api-naming.md: a tracked
// read takes the *rx.Track first and returns the plain value.

package rpc

import "github.com/monstercameron/GoWebFrameWerks/rx"

// Err returns the error of the most recent fetch, or nil.
func (pq *PagedQuery[PageParam, PageData]) Err(t *rx.Track) error {
	return pq.errorGetter()(t)
}

// HasMore reports whether another page can be fetched with FetchNext.
func (pq *PagedQuery[PageParam, PageData]) HasMore(t *rx.Track) bool {
	return pq.hasMoreGetter()(t)
}

// IsLoading reports whether the first page is being fetched.
func (pq *PagedQuery[PageParam, PageData]) IsLoading(t *rx.Track) bool {
	return pq.loadingGetter()(t)
}

// IsLoadingMore reports whether a further page is being fetched.
func (pq *PagedQuery[PageParam, PageData]) IsLoadingMore(t *rx.Track) bool {
	return pq.loadingMoreGetter()(t)
}
