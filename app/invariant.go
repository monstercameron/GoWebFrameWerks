package app

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// InvariantFailure captures a single failing or panicking runtime invariant
// reported by CheckInvariants.
type InvariantFailure struct {
	Name string
	Err  string
}

type invariantEntry struct {
	id    uint64
	name  string
	check func() error
}

var (
	invariantMu      sync.Mutex
	invariantNextID  uint64
	invariantEntries []invariantEntry
)

// Invariant registers a named runtime invariant check scoped to ctx's rx.Owner
// and ctx.Done(). The check runs whenever CheckInvariants (or the lazy browser
// hook window.__FW_CHECK_INVARIANTS__) is invoked.
//
// The returned unregister function removes the invariant immediately and is
// safe to call multiple times. Registration is automatically removed when ctx
// is cancelled or its rx.Owner is disposed.
func Invariant(ctx context.Context, name string, check func() error) (unregister func()) {
	noop := func() {}
	if check == nil {
		return noop
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return noop
	}
	owner, _ := rx.OwnerFromContext(ctx)
	if owner != nil && owner.Disposed() {
		return noop
	}

	invariantMu.Lock()
	invariantNextID++
	id := invariantNextID
	wasEmpty := len(invariantEntries) == 0
	invariantEntries = append(invariantEntries, invariantEntry{
		id:    id,
		name:  name,
		check: check,
	})
	if wasEmpty {
		syncInvariantGlobalHookLocked(true)
	}
	invariantMu.Unlock()

	var (
		once      sync.Once
		stopMu    sync.Mutex
		stopAfter func() bool
	)

	unregister = func() {
		once.Do(func() {
			stopMu.Lock()
			stop := stopAfter
			stopAfter = nil
			stopMu.Unlock()
			if stop != nil {
				stop()
			}

			invariantMu.Lock()
			for i := range invariantEntries {
				if invariantEntries[i].id == id {
					invariantEntries = append(invariantEntries[:i], invariantEntries[i+1:]...)
					break
				}
			}
			if len(invariantEntries) == 0 {
				syncInvariantGlobalHookLocked(false)
			}
			invariantMu.Unlock()
		})
	}

	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, unregister)
		stopMu.Lock()
		stopAfter = stop
		stopMu.Unlock()
		if ctx.Err() != nil {
			unregister()
			return unregister
		}
	}
	if owner != nil {
		owner.OnCleanup(unregister)
	}

	return unregister
}

// CheckInvariants executes all currently registered invariants in registration
// order, recovering any panic inside a check as an InvariantFailure. It
// returns nil when all active invariants pass (or none are registered).
func CheckInvariants() []InvariantFailure {
	invariantMu.Lock()
	if len(invariantEntries) == 0 {
		invariantMu.Unlock()
		return nil
	}
	snapshot := make([]invariantEntry, len(invariantEntries))
	copy(snapshot, invariantEntries)
	invariantMu.Unlock()

	var failures []InvariantFailure
	for i := range snapshot {
		entry := snapshot[i]
		if msg := runInvariantCheck(entry.check); msg != "" {
			failures = append(failures, InvariantFailure{
				Name: entry.name,
				Err:  msg,
			})
		}
	}
	if len(failures) == 0 {
		return nil
	}
	return failures
}

func runInvariantCheck(check func() error) (msg string) {
	if check == nil {
		return ""
	}
	defer func() {
		if r := recover(); r != nil {
			msg = formatInvariantPanic(r)
		}
	}()
	if err := check(); err != nil {
		return err.Error()
	}
	return ""
}

func formatInvariantPanic(r any) string {
	switch v := r.(type) {
	case error:
		if v != nil {
			return "panic: " + v.Error()
		}
		return "panic: nil error"
	case string:
		return "panic: " + v
	default:
		return "panic recovered"
	}
}
