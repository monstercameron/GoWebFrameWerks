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
	mu            sync.Mutex
	runCtx        context.Context
	cancelPrev    context.CancelFunc
	coalesceTo    time.Time
	coalesceTimer *time.Timer
	wg            sync.WaitGroup
}

func newWatchCoordinator(rootDir string, debounceMs int, onTrigger func(ctx context.Context)) *watchCoordinator {
	if debounceMs <= 0 {
		debounceMs = 100
	}
	return &watchCoordinator{
		rootDir:   rootDir,
		debounce:  time.Duration(debounceMs) * time.Millisecond,
		onTrigger: onTrigger,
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

	var timer *time.Timer
	var timerCh <-chan time.Time
	resetTimer := func() {
		if timer == nil {
			timer = time.NewTimer(w.debounce)
			timerCh = timer.C
			return
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(w.debounce)
		timerCh = timer.C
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
			w.mu.Unlock()
			if coalesced {
				continue
			}
			// Immediately cancel any stale in-flight build on new save.
			w.CancelBuild()
			resetTimer()

		case <-timerCh:
			timerCh = nil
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
