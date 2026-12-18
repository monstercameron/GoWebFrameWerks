package parallel

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func TestDevhookWorkersTraceSpan(t *testing.T) {
	t.Cleanup(devhook.ResetPerfTrace)
	devhook.ResetPerfTrace()

	reg := NewRegistry()
	task := Define(reg, "math.double", func(_ context.Context, n int) (int, error) {
		return n * 2, nil
	})

	pool := NewPool(reg, WithMaxWorkers(2))
	defer pool.Close()

	ctx := pool.BindRuntime(context.Background())
	got, err := task.Run(ctx, 21)
	if err != nil || got != 42 {
		t.Fatalf("task.Run(21) = (%d, %v), want (42, nil)", got, err)
	}

	spans := devhook.PerfTraceSnapshot()
	if !devhook.Enabled {
		if len(spans) != 0 {
			t.Fatalf("expected 0 spans when !fwdev, got %d", len(spans))
		}
		return
	}

	found := false
	for _, sp := range spans {
		if sp.Track == "Workers" && sp.Label == "parallel.math.double" && sp.Color == "tertiary-light" && sp.Detail != "" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected Workers/parallel.math.double span, got %+v", spans)
	}
}
