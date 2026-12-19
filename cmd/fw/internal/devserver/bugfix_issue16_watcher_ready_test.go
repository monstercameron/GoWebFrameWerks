package devserver

import (
	"context"
	"testing"
	"time"
)

// TestBugfixIssue16WatcherReadySignal covers #16 item 3: the watcher must
// announce that its directory watches are registered, so a test can edit files
// without sleeping and racing the watcher start-up. The signal must fire once,
// and a second markReady must not panic.
func TestBugfixIssue16WatcherReadySignal(t *testing.T) {
	dir := t.TempDir()
	wc := newWatchCoordinator(dir, 20, func(ctx context.Context) {})
	select {
	case <-wc.ready:
		t.Fatal("ready closed before Run registered watches")
	default:
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	errCh := make(chan error, 1)
	go func() { errCh <- wc.Run(ctx) }()

	select {
	case <-wc.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("ready not closed after Run started")
	}
	wc.markReady()
	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Run returned %v, want nil", err)
	}
}
