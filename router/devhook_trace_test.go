package router_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/router"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestDevhookNavigateTraceSpan(t *testing.T) {
	t.Cleanup(devhook.ResetPerfTrace)
	devhook.ResetPerfTrace()

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	m := router.New()
	m.Handle("/{$}", func(context.Context, *router.Context) h.Node { return h.Div(h.T("home")) })
	m.Handle("/users/{id}", func(context.Context, *router.Context) h.Node { return h.Div(h.T("user")) })

	rc := m.Bind(ctx, "/", nil)
	devhook.ResetPerfTrace()

	rc.Navigate("/users/42?tab=profile")

	spans := devhook.PerfTraceSnapshot()
	if !devhook.Enabled {
		if len(spans) != 0 {
			t.Fatalf("expected 0 spans when !fwdev, got %d", len(spans))
		}
		return
	}

	found := false
	for _, sp := range spans {
		if sp.Track == "Router" && sp.Label == "router.Navigate" && sp.Color == "tertiary" && sp.Detail == "/users/42" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected Router/router.Navigate span for /users/42, got %+v", spans)
	}
}
