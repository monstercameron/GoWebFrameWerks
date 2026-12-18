package app

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func TestDevhookTraceEnabledContract(t *testing.T) {
	t.Cleanup(devhook.ResetPerfTrace)
	devhook.ResetPerfTrace()

	start := devhook.NowMs()
	devhook.TraceSpan("DOM", "app.Mount", "secondary", start, "#app")

	spans := devhook.PerfTraceSnapshot()
	if !devhook.Enabled {
		if len(spans) != 0 {
			t.Fatalf("expected 0 spans when !fwdev, got %d", len(spans))
		}
		return
	}
	if len(spans) != 1 || spans[0].Track != "DOM" || spans[0].Label != "app.Mount" || spans[0].Detail != "#app" {
		t.Fatalf("unexpected DOM span under fwdev: %+v", spans)
	}
}
