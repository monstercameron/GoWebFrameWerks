package devserver

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

type watchCoordinator struct {
	rootDir       string
	debounce      time.Duration
	onTrigger     func(ctx context.Context)
	onCSSReload   func(files []string)
	mu            sync.Mutex
	runCtx        context.Context
	cancelPrev    context.CancelFunc
	coalesceTo    time.Time
	coalesceTimer *time.Timer
	wg            sync.WaitGroup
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
	w.wg.Add(1)
	w.mu.Unlock()

	go func() {
		defer w.wg.Done()
		defer cancel()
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

	if err := addWatchDirs(fsw, w.rootDir); err != nil {
		return err
	}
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

	pendingFiles := make([]string, 0, 4)
	pendingSeen := make(map[string]bool, 4)
	clearPending := func() {
		pendingFiles = pendingFiles[:0]
		clear(pendingSeen)
	}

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
			if ev.Has(fsnotify.Create) {
				_ = addWatchDirs(fsw, ev.Name)
			}
			if !isWatchedFile(ev.Name) {
				continue
			}
			w.mu.Lock()
			coalesced := time.Now().Before(w.coalesceTo)
			hasCSSHandler := w.onCSSReload != nil
			w.mu.Unlock()
			if coalesced {
				continue
			}
			rel := relativeWatchPath(w.rootDir, ev.Name)
			if !pendingSeen[rel] {
				pendingSeen[rel] = true
				pendingFiles = append(pendingFiles, rel)
			}
			if hasCSSHandler && isCSSOnlyChanges(pendingFiles) {
				resetTimer(cssDebounce)
				continue
			}
			// Immediately cancel any stale in-flight build on non-CSS save.
			w.CancelBuild()
			resetTimer(w.debounce)

		case <-timerCh:
			timerCh = nil
			batch := append([]string(nil), pendingFiles...)
			clearPending()

			w.mu.Lock()
			cssHandler := w.onCSSReload
			w.mu.Unlock()

			if cssHandler != nil && isCSSOnlyChanges(batch) {
				cssHandler(batch)
				continue
			}
			w.startBuild(ctx)

		case _, ok := <-fsw.Errors:
			if !ok {
				w.CancelBuild()
				w.wg.Wait()
				return nil
			}
		}
	}
}

func isCSSOnlyChanges(files []string) bool {
	if len(files) == 0 {
		return false
	}
	for _, f := range files {
		if !strings.EqualFold(filepath.Ext(f), ".css") {
			return false
		}
	}
	return true
}

func relativeWatchPath(rootDir, path string) string {
	if rootDir != "" {
		if rel, err := filepath.Rel(rootDir, path); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(path)
}

func addWatchDirs(fsw *fsnotify.Watcher, root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if name == ".git" || name == ".fw" || name == "dist" || name == "node_modules" || name == "vendor" {
			return filepath.SkipDir
		}
		_ = fsw.Add(path)
		return nil
	})
}

func isWatchedFile(path string) bool {
	base := filepath.Base(path)
	if strings.HasPrefix(base, ".fw-tmp-") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(base))
	switch ext {
	case ".go", ".css", ".html":
		return true
	}
	return base == "fw.json"
}
