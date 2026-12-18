package rpc

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func TestDevhookRPCTraceSpan(t *testing.T) {
	t.Cleanup(devhook.ResetPerfTrace)
	devhook.ResetPerfTrace()

	reg := NewRegistry()
	q := Query[string, string](reg, "users.get", AllowGET())
	a := Action[string, string](reg, "users.update")

	ctx := WithTransport(context.Background(), func(_ context.Context, _ string, _ ProcedureKind, _ Codec, in any, outPtr any) error {
		*(outPtr.(*string)) = "ok:" + in.(string)
		return nil
	})

	if got, err := q.Call(ctx, "alice"); err != nil || got != "ok:alice" {
		t.Fatalf("q.Call = (%q, %v), want (ok:alice, nil)", got, err)
	}
	if got, err := a.Call(ctx, "bob"); err != nil || got != "ok:bob" {
		t.Fatalf("a.Call = (%q, %v), want (ok:bob, nil)", got, err)
	}

	spans := devhook.PerfTraceSnapshot()
	if !devhook.Enabled {
		if len(spans) != 0 {
			t.Fatalf("expected 0 spans when !fwdev, got %d", len(spans))
		}
		return
	}

	var foundQ, foundA bool
	for _, sp := range spans {
		if sp.Track == "RPC" && sp.Label == "rpc.users.get" && sp.Color == "secondary-light" && sp.Detail == "GET" {
			foundQ = true
		}
		if sp.Track == "RPC" && sp.Label == "rpc.users.update" && sp.Color == "secondary-light" && sp.Detail == "POST" {
			foundA = true
		}
	}
	if !foundQ || !foundA {
		t.Fatalf("missing expected RPC spans (foundQ=%v, foundA=%v), got %+v", foundQ, foundA, spans)
	}
}
