package rx_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestDevhookFlushTraceSpan(t *testing.T) {
	t.Cleanup(func() {
		devhook.SetPerfHook(nil)
		devhook.ResetPerfTrace()
	})
	devhook.ResetPerfTrace()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	sig := rx.New(1)
	observed := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observed = sig.Get(tr)
	})
	if observed != 1 {
		t.Fatalf("observed = %d, want 1", observed)
	}

	devhook.ResetPerfTrace()

	// Verify perfHook runs outside Runtime lock (re-entrant Flush/Get must not deadlock).
	hookCalled := false
	devhook.SetPerfHook(func(sp devhook.PerfSpan) {
		if sp.Track == "Reactivity" && sp.Label == "rx.Flush" {
			hookCalled = true
			_ = sig.Peek()
			owner.Runtime().Flush()
		}
	})

	sig.Set(2)
	if observed != 2 {
		t.Fatalf("observed = %d, want 2", observed)
	}

	spans := devhook.PerfTraceSnapshot()
	if !devhook.Enabled {
		if len(spans) != 0 {
			t.Fatalf("expected 0 spans when !fwdev, got %d", len(spans))
		}
		return
	}

	if !hookCalled {
		t.Fatalf("expected perfHook to be called for rx.Flush under -tags fwdev")
	}
	found := false
	for _, sp := range spans {
		if sp.Track == "Reactivity" && sp.Label == "rx.Flush" && sp.Color == "primary" && sp.Detail == "1 computations" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected Reactivity/rx.Flush span with detail '1 computations', got %+v", spans)
	}
}
