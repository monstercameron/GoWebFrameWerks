package content

import (
	"context"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// LiveCollection wraps an owner-scoped reactive signal of slug-sorted content
// entries supporting incremental updates and cancellable polling.
type LiveCollection[T any] struct {
	mu     sync.Mutex
	sig    *rx.Signal[[]Entry[T]]
	ctx    context.Context
	cancel context.CancelFunc
}

func cloneAndSortEntries[T any](entries []Entry[T]) []Entry[T] {
	if len(entries) == 0 {
		return nil
	}
	out := slices.Clone(entries)
	slices.SortFunc(out, compareEntriesBySlug[T])
	return out
}

// NewLiveCollection creates a reactive LiveCollection seeded with initial
// entries and bound to ctx (and its rx.Owner if present). Disposing the owner
// or cancelling ctx stops any polling loops started on this collection.
func NewLiveCollection[T any](ctx context.Context, initial []Entry[T]) *LiveCollection[T] {
	if ctx == nil {
		ctx = context.Background()
	}
	lcCtx, cancel := context.WithCancel(ctx)
	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(cancel)
	}
	sig := rx.NewEqual(cloneAndSortEntries(initial), func(_, _ []Entry[T]) bool {
		return false
	})
	return &LiveCollection[T]{
		sig:    sig,
		ctx:    lcCtx,
		cancel: cancel,
	}
}

// Entries reactively reads the current slug-sorted entries slice.
func (c *LiveCollection[T]) Entries(t *rx.Track) []Entry[T] {
	if c == nil {
		return nil
	}
	return slices.Clone(c.sig.Get(t))
}

// Get reactively looks up an entry by slug.
func (c *LiveCollection[T]) Get(t *rx.Track, slug string) (Entry[T], bool) {
	if c == nil {
		var zero Entry[T]
		return zero, false
	}
	list := c.sig.Get(t)
	idx, found := slices.BinarySearchFunc(list, slug, func(e Entry[T], target string) int {
		return strings.Compare(e.Slug, target)
	})
	if !found {
		var zero Entry[T]
		return zero, false
	}
	return list[idx], true
}

// Upsert inserts entry or replaces the existing entry with the same Slug,
// keeping the collection deterministically sorted by Slug.
func (c *LiveCollection[T]) Upsert(entry Entry[T]) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	cur := c.sig.Peek()
	idx, found := slices.BinarySearchFunc(cur, entry.Slug, func(e Entry[T], target string) int {
		return strings.Compare(e.Slug, target)
	})
	if found {
		next := slices.Clone(cur)
		next[idx] = entry
		c.sig.Set(next)
		return
	}
	next := make([]Entry[T], len(cur)+1)
	copy(next[:idx], cur[:idx])
	next[idx] = entry
	copy(next[idx+1:], cur[idx:])
	c.sig.Set(next)
}

// Delete removes the entry with the given slug if present.
func (c *LiveCollection[T]) Delete(slug string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	cur := c.sig.Peek()
	idx, found := slices.BinarySearchFunc(cur, slug, func(e Entry[T], target string) int {
		return strings.Compare(e.Slug, target)
	})
	if !found {
		return
	}
	next := make([]Entry[T], 0, len(cur)-1)
	next = append(next, cur[:idx]...)
	next = append(next, cur[idx+1:]...)
	c.sig.Set(next)
}

// Replace atomically replaces all entries with a sorted copy of entries.
func (c *LiveCollection[T]) Replace(entries []Entry[T]) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sig.Set(cloneAndSortEntries(entries))
}

// StartPolling periodically calls load at interval and replaces the collection
// entries on success. Polling stops cleanly when the returned stop function is
// called, when ctx cancels, or when the collection's owning rx.Owner disposes.
//
// stop returns once polling has ended. Called on the polling goroutine, from
// load or from a watcher that runs as the loaded entries are set, it cannot
// wait for itself: it cancels and returns, and polling ends after that poll.
func (c *LiveCollection[T]) StartPolling(
	ctx context.Context,
	interval time.Duration,
	load func(context.Context) ([]Entry[T], error),
) (stop func()) {
	if c == nil || load == nil || interval <= 0 {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pollCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})

	// Also cancel when the collection's constructor/owner context ends.
	stopOwnerWatch := context.AfterFunc(c.ctx, cancel)

	// The polling goroutine's id, so that stop knows when it is called on it.
	var poller atomic.Uint64
	stop = func() {
		stopOwnerWatch()
		cancel()
		if id := poller.Load(); id != 0 && id == goroutineID() {
			return
		}
		<-done
	}

	if owner, ok := rx.OwnerFromContext(ctx); ok && owner != nil {
		owner.OnCleanup(stop)
	}

	go func() {
		defer close(done)
		defer stopOwnerWatch()
		poller.Store(goroutineID())

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
				if pollCtx.Err() != nil {
					return
				}
				entries, err := load(pollCtx)
				if err != nil || pollCtx.Err() != nil {
					continue
				}
				c.Replace(entries)
			}
		}
	}()

	return stop
}

// goroutineID returns the calling goroutine's id, read from the first line of
// its stack trace ("goroutine 7 [running]:"), or 0 where the runtime gives none.
func goroutineID() uint64 {
	var buf [32]byte
	fields := strings.Fields(string(buf[:runtime.Stack(buf[:], false)]))
	if len(fields) < 2 {
		return 0
	}
	id, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0
	}
	return id
}
