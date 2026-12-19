package rx

import (
	"context"
	"time"
)

// AutoSaveStatus describes the lifecycle state of an AutoSaveController.
type AutoSaveStatus int

const (
	// AutoSaveIdle means there are no unsaved edits.
	AutoSaveIdle AutoSaveStatus = iota
	// AutoSaveUnsaved means there are edits waiting to be saved.
	AutoSaveUnsaved
	// AutoSaveSaving means a save is in flight.
	AutoSaveSaving
	// AutoSaveSaved means the last save succeeded.
	AutoSaveSaved
	// AutoSaveError means the last save failed.
	AutoSaveError
)

// String returns the canonical lowercase name of the AutoSaveStatus.
func (s AutoSaveStatus) String() string {
	switch s {
	case AutoSaveIdle:
		return "idle"
	case AutoSaveUnsaved:
		return "unsaved"
	case AutoSaveSaving:
		return "saving"
	case AutoSaveSaved:
		return "saved"
	case AutoSaveError:
		return "error"
	default:
		return "unknown"
	}
}

// AutoSaveOptions configures optional equality comparison and lifecycle
// callbacks for AutoSave.
type AutoSaveOptions[T any] struct {
	// Equal compares two snapshots. When non-nil, edits that equal the last
	// saved/baseline snapshot skip saving.
	Equal func(a, b T) bool
	// OnSaved is invoked after a save succeeds with the saved snapshot and timestamp.
	OnSaved func(val T, at time.Time)
	// OnError is invoked when a save attempt returns a non-nil error.
	OnError func(err error)
}

// AutoSaveController observes a reactive source, debounces edits, serializes
// save calls with trailing-snapshot coalescing, and exposes reactive status
// signals bound to an Owner lifetime.
type AutoSaveController[T any] struct {
	ctx    context.Context
	owner  *Owner
	source Getter[T]
	save   func(context.Context, T) error
	delay  time.Duration
	opt    AutoSaveOptions[T]

	statusSig  *Signal[AutoSaveStatus]
	savedAtSig *Signal[time.Time]
	errSig     *Signal[error]
	dirtySig   *Signal[bool]

	pubMu mutex
	mu    mutex

	baseline    T
	hasBaseline bool
	hasSaved    bool

	latest    T
	hasLatest bool

	timer    *time.Timer
	timerGen uint64
	pending  bool

	saving      bool
	notifying   int
	queuedSave  bool
	queuedVal   T
	baselineGen uint64
	// stateSeq counts changes to latest, baseline and saving. equalUnlocked uses
	// it to detect that state moved while the user Equal ran unlocked.
	stateSeq   uint64
	saveCancel context.CancelFunc
	saveDoneCh chan struct{}

	stopCtx  func() bool
	disposed bool
}

// AutoSave watches source (skipping its initial baseline value so opening an
// existing record starts AutoSaveIdle without saving), debounces subsequent
// changes by delay, and serializes calls to save. All timers and in-flight
// work are cancelled when ctx's Owner disposes or ctx is done.
//
// If ctx does not carry an rx.Owner, AutoSave snapshots the initial baseline
// without registering a reactive watcher, so automatic debounced saves are
// inactive and only explicit SaveNow() or Flush() calls trigger saves.
//
// A pending edit is dropped when the owner disposes: its debounce timer is
// cancelled, and an in-flight save is aborted. Flush does nothing once the
// context is done, and the owner cancels its context before running cleanups,
// so a Flush registered with owner.OnCleanup saves nothing. Flush or SaveNow
// must run before the owner disposes, for example from the component code that
// tears the screen down:
//
//	doc := rx.AutoSave(ctx, source.Get, 500*time.Millisecond, save)
//	// ... on the teardown path, before the owner is disposed:
//	doc.Flush()
func AutoSave[T any](
	ctx context.Context,
	source Getter[T],
	delay time.Duration,
	save func(context.Context, T) error,
	opts ...AutoSaveOptions[T],
) *AutoSaveController[T] {
	if ctx == nil {
		ctx = context.Background()
	}
	if delay < 0 {
		delay = 0
	}
	var opt AutoSaveOptions[T]
	for _, o := range opts {
		if o.Equal != nil {
			opt.Equal = o.Equal
		}
		if o.OnSaved != nil {
			opt.OnSaved = o.OnSaved
		}
		if o.OnError != nil {
			opt.OnError = o.OnError
		}
	}

	owner, hasOwner := OwnerFromContext(ctx)
	c := &AutoSaveController[T]{
		ctx:        ctx,
		owner:      owner,
		source:     source,
		save:       save,
		delay:      delay,
		opt:        opt,
		statusSig:  New(AutoSaveIdle),
		savedAtSig: NewEqual(time.Time{}, func(a, b time.Time) bool { return a.Equal(b) }),
		errSig:     NewEqual[error](nil, sameNilErr),
		dirtySig:   New(false),
	}

	if ctx.Err() != nil || (hasOwner && owner.Disposed()) {
		c.disposed = true
		return c
	}

	if hasOwner {
		owner.OnCleanup(c.dispose)
	}
	if ctx.Done() != nil {
		sc := context.AfterFunc(ctx, c.dispose)
		c.mu.Lock()
		if c.disposed {
			c.mu.Unlock()
			sc()
			return c
		}
		c.stopCtx = sc
		c.mu.Unlock()
	}

	if source != nil {
		if hasOwner {
			initialized := false
			watchWithOwner(owner, func(t *Track) {
				val := source(t)
				if !initialized {
					initialized = true
					c.mu.Lock()
					if !c.hasBaseline {
						c.baseline = val
						c.stateSeq++
						c.hasBaseline = true
					}
					c.latest = val
					c.stateSeq++
					c.hasLatest = true
					c.mu.Unlock()
					return
				}
				c.onSourceChange(val)
			})
		} else {
			val := source(Untracked())
			c.mu.Lock()
			c.baseline = val
			c.stateSeq++
			c.hasBaseline = true
			c.latest = val
			c.stateSeq++
			c.hasLatest = true
			c.mu.Unlock()
		}
	}

	return c
}

// Status returns the reactive Signal holding the current AutoSaveStatus.
func (c *AutoSaveController[T]) Status(t *Track) AutoSaveStatus {
	return c.statusSig.Get(t)
}

// SavedAt returns the reactive Signal holding the timestamp of the most recent
// successful save (zero time.Time until a save completes).
func (c *AutoSaveController[T]) SavedAt(t *Track) time.Time {
	return c.savedAtSig.Get(t)
}

// Err returns the reactive Signal holding the error from the most recent
// failed save, or nil when idle/saving/saved.
func (c *AutoSaveController[T]) Err(t *Track) error {
	return c.errSig.Get(t)
}

// dirtyGetter returns a reactive Getter[bool] reporting whether unsaved changes exist.
func (c *AutoSaveController[T]) dirtyGetter() Getter[bool] {
	return c.dirtySig.Get
}

func (c *AutoSaveController[T]) isContextDead() bool {
	return (c.ctx != nil && c.ctx.Err() != nil) || (c.owner != nil && c.owner.Disposed())
}

func (c *AutoSaveController[T]) isDisposed() bool {
	c.mu.Lock()
	d := c.disposed
	c.mu.Unlock()
	return d || c.isContextDead()
}

func (c *AutoSaveController[T]) publish(fn func()) {
	publishRxBatch(c.ctx, &c.pubMu, func() bool {
		return !c.isDisposed()
	}, fn)
}

func (c *AutoSaveController[T]) dispose() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.disposed {
		c.mu.Unlock()
		return
	}
	c.disposed = true
	c.pending = false
	c.queuedSave = false
	c.timerGen++
	oldTimer := c.timer
	c.timer = nil
	cancelSave := c.saveCancel
	c.saveCancel = nil
	sc := c.stopCtx
	c.stopCtx = nil
	c.mu.Unlock()

	if oldTimer != nil {
		oldTimer.Stop()
	}
	if cancelSave != nil {
		cancelSave()
	}
	if sc != nil {
		sc()
	}
}

// equalUnlocked reports whether a and b are equal under the user Equal. It is
// called with c.mu held and releases the lock around the callback, so Equal may
// re-enter the controller. If the state moved while the lock was released
// (stateSeq changed), it reports false: the caller then saves rather than drop
// an edit. If Equal panics the lock stays released, as before this helper.
func (c *AutoSaveController[T]) equalUnlocked(a, b T, seq uint64) bool {
	if c.opt.Equal == nil {
		return false
	}
	c.mu.Unlock()
	eq := c.opt.Equal(a, b)
	c.mu.Lock()
	return eq && c.stateSeq == seq
}

func (c *AutoSaveController[T]) onSourceChange(val T) {
	c.mu.Lock()
	if c.disposed || c.isContextDead() {
		c.mu.Unlock()
		return
	}
	c.latest = val
	c.stateSeq++
	c.hasLatest = true

	if c.saving {
		c.queuedSave = true
		c.queuedVal = val
		c.mu.Unlock()
		c.publish(func() {
			c.dirtySig.Set(true)
		})
		return
	}

	seq := c.stateSeq
	if c.hasBaseline && c.equalUnlocked(c.baseline, val, seq) {
		old := c.timer
		c.timer = nil
		c.timerGen++
		c.pending = false
		nextStatus := AutoSaveIdle
		if c.hasSaved {
			nextStatus = AutoSaveSaved
		}
		c.mu.Unlock()
		if old != nil {
			old.Stop()
		}
		c.publish(func() {
			c.dirtySig.Set(false)
			c.statusSig.Set(nextStatus)
		})
		return
	}

	old := c.timer
	c.timerGen++
	myGen := c.timerGen
	c.pending = true
	if c.save != nil {
		c.timer = time.AfterFunc(c.delay, func() {
			c.onDebounceFire(myGen)
		})
	}
	c.mu.Unlock()
	if old != nil {
		old.Stop()
	}
	c.publish(func() {
		c.dirtySig.Set(true)
		c.statusSig.Set(AutoSaveUnsaved)
	})
}

func (c *AutoSaveController[T]) onDebounceFire(gen uint64) {
	c.mu.Lock()
	if c.disposed || !c.pending || c.timerGen != gen {
		c.mu.Unlock()
		return
	}
	if c.isContextDead() {
		c.mu.Unlock()
		c.dispose()
		return
	}
	c.pending = false
	c.timer = nil
	if c.save == nil {
		c.mu.Unlock()
		return
	}
	val := c.latest
	seq := c.stateSeq
	if c.hasBaseline && c.equalUnlocked(c.baseline, val, seq) {
		nextStatus := AutoSaveIdle
		if c.hasSaved {
			nextStatus = AutoSaveSaved
		}
		c.mu.Unlock()
		c.publish(func() {
			c.dirtySig.Set(false)
			c.statusSig.Set(nextStatus)
		})
		return
	}
	if c.saving {
		c.queuedSave = true
		c.queuedVal = val
		c.mu.Unlock()
		return
	}
	c.runSaveLoopLocked(val)
}

// runSaveLoopLocked executes serialized saves starting with val.
// Caller must hold c.mu with c.saving == false. Returns with c.mu unlocked.
func (c *AutoSaveController[T]) runSaveLoopLocked(val T) {
	c.saving = true
	c.stateSeq++
	doneCh := make(chan struct{})
	c.saveDoneCh = doneCh
	closed := false
	defer func() {
		if !closed {
			c.mu.Lock()
			c.saving = false
			c.stateSeq++
			if c.saveDoneCh == doneCh {
				c.saveDoneCh = nil
			}
			c.mu.Unlock()
			close(doneCh)
		}
	}()

	finishLocked := func() {
		c.saving = false
		c.stateSeq++
		if c.saveDoneCh == doneCh {
			c.saveDoneCh = nil
		}
		closed = true
	}

	notifyLocked := func(fn func()) {
		c.notifying++
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			c.notifying--
			c.mu.Unlock()
		}()
		fn()
	}

	for {
		if c.disposed || c.isContextDead() || c.save == nil {
			finishLocked()
			c.mu.Unlock()
			close(doneCh)
			return
		}
		gen := c.baselineGen
		saveCtx, cancel := context.WithCancel(c.ctx)
		c.saveCancel = cancel
		saveFn := c.save
		notifyLocked(func() {
			c.publish(func() {
				c.statusSig.Set(AutoSaveSaving)
				c.errSig.Set(nil)
			})
		})

		err := saveFn(saveCtx, val)
		cancel()

		now := time.Now()
		c.mu.Lock()
		c.saveCancel = nil

		if c.disposed || c.isContextDead() {
			c.queuedSave = false
			finishLocked()
			c.mu.Unlock()
			close(doneCh)
			return
		}

		// Record was switched via ResetBaseline while save was in flight.
		if c.baselineGen != gen {
			if c.queuedSave {
				nextVal := c.queuedVal
				c.queuedSave = false
				seq := c.stateSeq
				if c.hasBaseline && c.equalUnlocked(c.baseline, nextVal, seq) {
					nextStatus := AutoSaveIdle
					if c.hasSaved {
						nextStatus = AutoSaveSaved
					}
					notifyLocked(func() {
						c.publish(func() {
							c.dirtySig.Set(false)
							c.statusSig.Set(nextStatus)
						})
					})
					c.mu.Lock()
					if c.queuedSave && !c.disposed && !c.isContextDead() {
						val = c.queuedVal
						c.queuedSave = false
						continue
					}
					finishLocked()
					c.mu.Unlock()
					close(doneCh)
					return
				}
				val = nextVal
				continue
			}
			finishLocked()
			c.mu.Unlock()
			close(doneCh)
			return
		}

		if err != nil {
			onErr := c.opt.OnError
			if c.queuedSave {
				nextVal := c.queuedVal
				c.queuedSave = false
				notifyLocked(func() {
					c.publish(func() {
						c.errSig.Set(err)
						c.dirtySig.Set(true)
					})
					if onErr != nil && !c.isDisposed() {
						onErr(err)
					}
				})
				c.mu.Lock()
				if c.queuedSave {
					val = c.queuedVal
					c.queuedSave = false
				} else {
					val = nextVal
				}
				continue
			}
			notifyLocked(func() {
				c.publish(func() {
					c.errSig.Set(err)
					c.dirtySig.Set(true)
					c.statusSig.Set(AutoSaveError)
				})
				if onErr != nil && !c.isDisposed() {
					onErr(err)
				}
			})
			c.mu.Lock()
			if c.queuedSave && !c.disposed && !c.isContextDead() {
				val = c.queuedVal
				c.queuedSave = false
				continue
			}
			finishLocked()
			c.mu.Unlock()
			close(doneCh)
			return
		}

		// Save succeeded.
		savedVal := val
		c.baseline = savedVal
		c.stateSeq++
		c.hasBaseline = true
		c.hasSaved = true
		onSaved := c.opt.OnSaved

		if c.queuedSave {
			nextVal := c.queuedVal
			c.queuedSave = false
			seq := c.stateSeq
			if c.equalUnlocked(c.baseline, nextVal, seq) {
				notifyLocked(func() {
					c.publish(func() {
						c.errSig.Set(nil)
						c.savedAtSig.Set(now)
						c.dirtySig.Set(false)
						c.statusSig.Set(AutoSaveSaved)
					})
					if onSaved != nil && !c.isDisposed() {
						onSaved(savedVal, now)
					}
				})
				c.mu.Lock()
				if c.queuedSave && !c.disposed && !c.isContextDead() {
					val = c.queuedVal
					c.queuedSave = false
					continue
				}
				finishLocked()
				c.mu.Unlock()
				close(doneCh)
				return
			}
			notifyLocked(func() {
				c.publish(func() {
					c.savedAtSig.Set(now)
				})
				if onSaved != nil && !c.isDisposed() {
					onSaved(savedVal, now)
				}
			})
			c.mu.Lock()
			if c.queuedSave {
				val = c.queuedVal
				c.queuedSave = false
			} else {
				val = nextVal
			}
			continue
		}

		notifyLocked(func() {
			c.publish(func() {
				c.errSig.Set(nil)
				c.savedAtSig.Set(now)
				c.dirtySig.Set(false)
				c.statusSig.Set(AutoSaveSaved)
			})
			if onSaved != nil && !c.isDisposed() {
				onSaved(savedVal, now)
			}
		})
		c.mu.Lock()
		if c.queuedSave && !c.disposed && !c.isContextDead() {
			val = c.queuedVal
			c.queuedSave = false
			continue
		}
		finishLocked()
		c.mu.Unlock()
		close(doneCh)
		return
	}
}

// ResetBaseline sets a clean baseline snapshot (e.g. when switching to another
// record), cancels any pending debounce timer, clears errors, and resets status
// to AutoSaveIdle without triggering a save.
func (c *AutoSaveController[T]) ResetBaseline(val T) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.baselineGen++
	c.baseline = val
	c.stateSeq++
	c.hasBaseline = true
	c.hasSaved = false
	c.latest = val
	c.stateSeq++
	c.hasLatest = true
	old := c.timer
	c.timer = nil
	c.timerGen++
	c.pending = false
	c.queuedSave = false
	dead := c.disposed || c.isContextDead()
	c.mu.Unlock()

	if old != nil {
		old.Stop()
	}
	if !dead {
		c.publish(func() {
			c.errSig.Set(nil)
			c.dirtySig.Set(false)
			c.statusSig.Set(AutoSaveIdle)
		})
	}
}

// Cancel cancels any pending debounce timer without triggering a save.
func (c *AutoSaveController[T]) Cancel() {
	if c == nil {
		return
	}
	c.mu.Lock()
	old := c.timer
	c.timer = nil
	c.timerGen++
	c.pending = false
	c.mu.Unlock()
	if old != nil {
		old.Stop()
	}
}

// Flush immediately saves synchronously if there are unsaved or pending
// changes (or waits for an in-flight save and any queued trailing save to
// finish). If the controller is already clean/idle, Flush is a no-op.
func (c *AutoSaveController[T]) Flush() {
	if c == nil || c.save == nil {
		return
	}
	c.mu.Lock()
	if c.disposed || c.isContextDead() {
		c.mu.Unlock()
		return
	}
	if c.pending {
		old := c.timer
		c.timer = nil
		c.timerGen++
		c.pending = false
		val := c.latest
		if c.saving {
			c.queuedSave = true
			c.queuedVal = val
			reentrant := c.notifying > 0
			doneCh := c.saveDoneCh
			c.mu.Unlock()
			if old != nil {
				old.Stop()
			}
			if !reentrant {
				c.waitDone(doneCh)
			}
			return
		}
		if old != nil {
			old.Stop()
		}
		c.runSaveLoopLocked(val)
		return
	}
	if c.saving {
		reentrant := c.notifying > 0
		if reentrant && !c.queuedSave && c.dirtySig.Peek() && c.statusSig.Peek() == AutoSaveError && c.hasLatest {
			c.queuedSave = true
			c.queuedVal = c.latest
		}
		doneCh := c.saveDoneCh
		c.mu.Unlock()
		if !reentrant {
			c.waitDone(doneCh)
		}
		return
	}
	if c.dirtySig.Peek() {
		val := c.latest
		c.runSaveLoopLocked(val)
		return
	}
	c.mu.Unlock()
}

// SaveNow immediately saves the current value read from source(Untracked())
// synchronously, cancelling any pending debounce timer. If a save is already
// in flight, it queues the snapshot and waits for it to complete.
func (c *AutoSaveController[T]) SaveNow() {
	if c == nil || c.save == nil {
		return
	}
	if c.isDisposed() {
		return
	}
	var val T
	if c.source != nil {
		val = c.source(Untracked())
	} else {
		c.mu.Lock()
		val = c.latest
		c.mu.Unlock()
	}

	c.mu.Lock()
	if c.disposed || c.isContextDead() {
		c.mu.Unlock()
		return
	}
	old := c.timer
	c.timer = nil
	c.timerGen++
	c.pending = false
	c.latest = val
	c.stateSeq++
	c.hasLatest = true
	if c.saving {
		c.queuedSave = true
		c.queuedVal = val
		reentrant := c.notifying > 0
		doneCh := c.saveDoneCh
		c.mu.Unlock()
		if old != nil {
			old.Stop()
		}
		if !reentrant {
			c.waitDone(doneCh)
		}
		return
	}
	if old != nil {
		old.Stop()
	}
	c.runSaveLoopLocked(val)
}

func (c *AutoSaveController[T]) waitDone(doneCh chan struct{}) {
	if doneCh == nil {
		return
	}
	if c.ctx != nil && c.ctx.Done() != nil {
		select {
		case <-doneCh:
		case <-c.ctx.Done():
		}
		return
	}
	<-doneCh
}
