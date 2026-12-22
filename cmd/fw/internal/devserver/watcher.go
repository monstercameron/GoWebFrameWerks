package devserver

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

type watchCoordinator struct {
	rootDir       string
	debounce      time.Duration
	onTrigger     func(ctx context.Context)
	onCSSReload   func(files []string)
	onWatchError  func(error)
	paths         watchPaths
	mu            sync.Mutex
	runCtx        context.Context
	cancelPrev    context.CancelFunc
	coalesceTo    time.Time
	coalesceTimer *time.Timer
	wg            sync.WaitGroup
	// lastBuild closes when the newest build goroutine ends. The next build waits
	// for it: two builds at once would write the same files, and a server restart
	// skips itself while another one runs.
	lastBuild chan struct{}
	// failed is whether the last finished build failed. missed is whether a change
	// that only matters after a failure came since the running build started.
	failed, missed bool
	// ready closes once Run has registered its directory watches. Edits made
	// before that point are never seen, so tests wait on it instead of sleeping.
	ready     chan struct{}
	readyOnce sync.Once
}

func newWatchCoordinator(rootDir string, debounceMs int, onTrigger func(ctx context.Context)) *watchCoordinator {
	if debounceMs <= 0 {
		debounceMs = 100
	}
	return &watchCoordinator{
		rootDir:   rootDir,
		debounce:  time.Duration(debounceMs) * time.Millisecond,
		onTrigger: onTrigger,
		ready:     make(chan struct{}),
	}
}

// markReady closes the ready channel exactly once.
func (w *watchCoordinator) markReady() {
	if w.ready == nil {
		return
	}
	w.readyOnce.Do(func() { close(w.ready) })
}

// SetCSSReloadHandler registers a fast-path callback invoked when a watcher
// burst contains only .css changes, skipping Go/Wasm rebuilds and server restarts.
func (w *watchCoordinator) SetCSSReloadHandler(fn func(files []string)) {
	w.mu.Lock()
	w.onCSSReload = fn
	w.mu.Unlock()
}

// BuildFinished records how a build ended. After a failure every change that
// could be the fix starts a build, also one that came while the build ran.
func (w *watchCoordinator) BuildFinished(failed bool) {
	w.mu.Lock()
	w.failed = failed
	retry := failed && w.missed
	w.missed = false
	parent := w.runCtx
	w.mu.Unlock()
	if retry && parent != nil {
		w.startBuild(parent)
	}
}

// noteRetryChange records a change that needs a build only after a failed one,
// and reports whether to start that build now.
func (w *watchCoordinator) noteRetryChange() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.missed = true
	return w.failed
}

// watchError reports that changes may go unseen.
func (w *watchCoordinator) watchError(err error) {
	if w.onWatchError != nil {
		w.onWatchError(err)
	}
}

// CancelBuild immediately cancels any in-flight build context and pending coalesced trigger.
func (w *watchCoordinator) CancelBuild() {
	w.mu.Lock()
	cancel := w.cancelPrev
	w.cancelPrev = nil
	if w.coalesceTimer != nil {
		w.coalesceTimer.Stop()
		w.coalesceTimer = nil
	}
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Wait blocks until any in-flight build goroutine finishes.
func (w *watchCoordinator) Wait() {
	w.wg.Wait()
}

// Coalesce suppresses duplicate fsnotify watcher bursts for duration d during
// atomic MCP edits and schedules a single coalesced rebuild after d.
func (w *watchCoordinator) Coalesce(d time.Duration) {
	if d <= 0 {
		d = w.debounce
	}
	w.CancelBuild()
	w.mu.Lock()
	w.coalesceTo = time.Now().Add(d)
	parentCtx := w.runCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	w.coalesceTimer = time.AfterFunc(d, func() {
		if parentCtx.Err() != nil {
			return
		}
		w.startBuild(parentCtx)
	})
	w.mu.Unlock()
}

func (w *watchCoordinator) startBuild(parent context.Context) {
	w.CancelBuild()
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		return
	}
	buildCtx, cancel := context.WithCancel(parent)
	w.mu.Lock()
	w.cancelPrev = cancel
	prev, done := w.lastBuild, make(chan struct{})
	w.lastBuild = done
	w.wg.Add(1)
	w.mu.Unlock()

	go func() {
		defer w.wg.Done()
		defer close(done)
		defer cancel()
		if prev != nil {
			<-prev // canceled above, so it ends soon
		}
		if buildCtx.Err() != nil {
			return
		}
		w.mu.Lock()
		w.missed = false
		w.mu.Unlock()
		w.onTrigger(buildCtx)
	}()
}

// Run watches rootDir recursively via fsnotify until ctx is canceled.
func (w *watchCoordinator) Run(ctx context.Context) error {
	w.mu.Lock()
	w.runCtx = ctx
	w.mu.Unlock()

	if w.rootDir == "" {
		w.markReady()
		<-ctx.Done()
		w.CancelBuild()
		w.wg.Wait()
		return nil
	}
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fsw.Close()

	var reported bool
	tree := newWatchTree(w.rootDir, w.paths, fsw.Add,
		func(dir string) { _ = fsw.Remove(dir) }, // it is gone already when the directory was deleted
		func(err error) {
			if !reported { // one full watch table fails for every directory after it
				reported = true
				w.watchError(err)
			}
		})
	tree.addTree(w.rootDir)
	w.markReady()

	var timer *time.Timer
	var timerCh <-chan time.Time
	resetTimer := func(d time.Duration) {
		if timer == nil {
			timer = time.NewTimer(d)
			timerCh = timer.C
			return
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(d)
		timerCh = timer.C
	}

	cssDebounce := w.debounce
	if cssDebounce > 15*time.Millisecond {
		cssDebounce = 15 * time.Millisecond
	}

	pendingCSS := make([]string, 0, 4)
	pendingBuild := false

	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			w.CancelBuild()
			w.wg.Wait()
			return nil

		case ev, ok := <-fsw.Events:
			if !ok {
				w.CancelBuild()
				w.wg.Wait()
				return nil
			}
			need := changeNone
			var css []string
			for _, rel := range tree.apply(ev) {
				c := tree.classify(rel)
				if c == changeCSS {
					css = append(css, rel)
				}
				need = max(need, c)
			}
			if need == changeNone {
				continue
			}
			w.mu.Lock()
			coalesced := time.Now().Before(w.coalesceTo)
			cssHandler := w.onCSSReload
			w.mu.Unlock()
			if coalesced {
				continue
			}
			for _, rel := range css {
				if !slices.Contains(pendingCSS, rel) {
					pendingCSS = append(pendingCSS, rel)
				}
			}
			if need < changeBuild && w.noteRetryChange() {
				need = changeBuild
			}
			if need == changeCSS && cssHandler == nil {
				need = changeBuild
			}
			pendingBuild = pendingBuild || need == changeBuild
			switch {
			case pendingBuild:
				// Immediately cancel any stale in-flight build.
				w.CancelBuild()
				resetTimer(w.debounce)
			case need == changeCSS:
				resetTimer(cssDebounce)
			}

		case <-timerCh:
			timerCh = nil
			css, build := pendingCSS, pendingBuild
			pendingCSS, pendingBuild = nil, false

			w.mu.Lock()
			cssHandler, failed := w.onCSSReload, w.failed
			w.mu.Unlock()

			// A page that is still up on the last good build shows new styles
			// although the build fails.
			if cssHandler != nil && len(css) > 0 && (!build || failed) {
				cssHandler(css)
			}
			if build {
				w.startBuild(ctx)
			}

		case err, ok := <-fsw.Errors:
			if !ok {
				w.CancelBuild()
				w.wg.Wait()
				return nil
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				// Changes were lost, so look at the whole tree again and build.
				tree.addTree(w.rootDir)
				pendingBuild = true
				w.CancelBuild()
				resetTimer(w.debounce)
			}
		}
	}
}

func relativeWatchPath(rootDir, path string) string {
	if rootDir != "" {
		if rel, err := filepath.Rel(rootDir, path); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(path)
}
