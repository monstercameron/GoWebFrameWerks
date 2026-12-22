package rx

import (
	"context"
	"time"
)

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
