package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// While a Batch is open, a Record from another goroutine joins that batch. The
// history stays unchanged until the batch closes, and then it holds one
// composite entry labelled after the batch.
func TestCommandHistoryBatchAbsorbsRecordFromOtherGoroutine(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	h := rx.NewCommandHistory(ctx)

	inBatch := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		h.Batch("A", func() {
			h.Record(rx.Command{Label: "a1", Do: func() {}, Undo: func() {}})
			close(inBatch)
			<-release
		})
		close(done)
	}()

	<-inBatch
	h.Record(rx.Command{Label: "B", Do: func() {}, Undo: func() {}})
	if got := h.UndoLen(); got != 0 {
		t.Fatalf("got UndoLen %d while the batch is open, want 0 (other goroutine's Record joins the batch)", got)
	}

	close(release)
	<-done
	if got := h.UndoLen(); got != 1 {
		t.Fatalf("got UndoLen %d after the batch closes, want 1", got)
	}
}
