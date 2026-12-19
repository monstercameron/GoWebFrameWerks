package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestSelectorO1Fanout(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	selected := rx.New(0)
	sel := rx.NewSelector(ctx, selected.Get)

	const rows = 1000
	runs := make([]int, rows)
	active := make([]bool, rows)

	for i := 0; i < rows; i++ {
		id := i + 1
		idx := i
		rx.WatchSync(ctx, func(tr *rx.Track) {
			runs[idx]++
			active[idx] = sel.IsSelected(tr, id)
		})
	}

	// Selecting row 501 must re-run ONLY row 501 (1 watcher out of 1,000).
	selected.Set(501)
	if !active[500] || !sel.PeekSelected(501) {
		t.Fatal("row 501 not active after select")
	}
	totalExtra := 0
	for i := 0; i < rows; i++ {
		totalExtra += runs[i] - 1
	}
	if totalExtra != 1 {
		t.Fatalf("extra watcher runs after first select = %d, want 1", totalExtra)
	}

	// Changing selection 501 -> 42 must re-run ONLY rows 501 and 42 (2 watchers total).
	selected.Set(42)
	if active[500] || !active[41] {
		t.Fatalf("selection transition failed: active[500]=%v active[41]=%v", active[500], active[41])
	}
	totalExtra = 0
	for i := 0; i < rows; i++ {
		totalExtra += runs[i] - 1
	}
	if totalExtra != 3 {
		t.Fatalf("total extra watcher runs = %d, want 3 (1 + 2)", totalExtra)
	}
}

func BenchmarkSelector1000Mount(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		ctx, root := rx.NewRootContext(context.Background())
		selected := rx.New(0)
		sel := rx.NewSelector(ctx, selected.Get)
		var sink bool
		for i := 0; i < 1000; i++ {
			id := i + 1
			rx.WatchSync(ctx, func(tr *rx.Track) {
				sink = sel.IsSelected(tr, id)
			})
		}
		_ = sink
		root.Dispose()
	}
}
