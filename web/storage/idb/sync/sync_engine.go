package idbsync

import (
	"context"
)

// SyncNow executes a Push-then-Pull synchronization cycle:
//  1. Pushes pending outbox mutations via Options.Push and clears pushed entries.
//  2. Pulls remote deltas since the last cursor via Options.Pull.
//  3. Resolves conflicts against local records via Options.OnConflict.
//  4. Persists merged records/deletions atomically to IndexedDB, updates List(),
//     and broadcasts to sibling tabs.
//
// If Push or Pull fails (for example while offline), unpushed mutations are
// preserved in the outbox for retry and Status transitions to StatusOffline or
// StatusError.
func (e *Engine[T]) SyncNow(ctx context.Context) error {
	if err := e.checkReady(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = e.ctx
	}
	if err := ctx.Err(); err != nil {
		e.errSig.Set(err)
		e.statusSig.Set(e.statusForError(err))
		return err
	}

	e.syncMu.Lock()
	defer e.syncMu.Unlock()

	if err := e.checkReady(); err != nil {
		return err
	}

	e.statusSig.Set(StatusSyncing)

	// Step 1: Push pending outbox mutations.
	snapEntries := e.snapshotOutbox()
	var pushedDeletes map[string]struct{}
	if len(snapEntries) > 0 && e.push != nil {
		muts := make([]Mutation[T], len(snapEntries))
		for i, entry := range snapEntries {
			muts[i] = entry.mut
		}
		if err := e.push(ctx, muts); err != nil {
			e.errSig.Set(err)
			e.statusSig.Set(e.statusForError(err))
			return err
		}
		if e.metaStore != "" {
			if err := e.deletePersistedOutbox(ctx, snapEntries); err != nil {
				e.errSig.Set(err)
				e.statusSig.Set(StatusError)
				return err
			}
		}
		pushedDeletes = pushedDeleteIDs(snapEntries)
		remaining := e.clearPushed(snapEntries)
		e.pendingSig.Set(remaining)
	}

	// Step 2: Pull remote deltas and merge with local IndexedDB state.
	if e.pull != nil {
		e.mu.Lock()
		since := e.cursor
		e.mu.Unlock()

		remoteItems, deletedIDs, serverCursor, err := e.pull(ctx, since)
		if err != nil {
			e.errSig.Set(err)
			e.statusSig.Set(e.statusForError(err))
			return err
		}

		nextCursor := since
		if serverCursor > nextCursor {
			nextCursor = serverCursor
		}

		merged, err := e.applyRemoteDeltaWithCursor(ctx, remoteItems, deletedIDs, since, nextCursor, pushedDeletes)
		if err != nil {
			e.errSig.Set(err)
			e.statusSig.Set(StatusError)
			return err
		}

		e.mu.Lock()
		if nextCursor > e.cursor {
			e.cursor = nextCursor
		}
		e.mu.Unlock()

		e.sortItems(merged)
		e.list.SetAll(merged)
		e.notifyPeers("sync")
	}

	e.errSig.Set(nil)
	e.statusSig.Set(StatusIdle)
	return nil
}
