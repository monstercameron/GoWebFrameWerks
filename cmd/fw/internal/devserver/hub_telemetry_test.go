package devserver

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/telemetry"
)

func TestWaitOnStoreConsoleMatch(t *testing.T) {
	s := telemetry.NewStore()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	var res telemetry.WaitResult
	go func() {
		done <- waitOnStore(ctx, s, telemetry.WaitRequest{Condition: telemetry.WaitConsoleMatch, Contains: "ready"}, &res)
	}()
	s.AddConsole(telemetry.ConsoleEntry{Level: "log", Source: telemetry.SourceJS, Text: "starting"})
	s.AddConsole(telemetry.ConsoleEntry{Level: "log", Source: telemetry.SourceJS, Text: "app ready"})
	if err := <-done; err != nil {
		t.Fatalf("waitOnStore: %v", err)
	}
	if res.Entry == nil || res.Entry.Text != "app ready" {
		t.Errorf("matched entry = %+v, want %q", res.Entry, "app ready")
	}
}

func TestWaitOnStoreTimesOutWithCode(t *testing.T) {
	s := telemetry.NewStore()
	s.BeginRequest("1", telemetry.NetworkEntry{Method: "GET", URL: "http://h/a"}, 0, false)
	tests := []struct {
		name string
		req  telemetry.WaitRequest
	}{
		{"network busy", telemetry.WaitRequest{Condition: telemetry.WaitNetworkIdle, QuietMs: 50}},
		{"console empty", telemetry.WaitRequest{Condition: telemetry.WaitConsoleMatch, Contains: "never"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			defer cancel()
			var res telemetry.WaitResult
			err := waitOnStore(ctx, s, tc.req, &res)
			if err == nil {
				t.Fatal("waitOnStore succeeded, want a timeout")
			}
			var coded interface{ FWCode() string }
			if !errors.As(err, &coded) || coded.FWCode() != telemetry.CodeWaitTimeout {
				t.Errorf("error = %v, want code %s", err, telemetry.CodeWaitTimeout)
			}
		})
	}
}

func TestWaitOnStoreNetworkIdleAfterFinish(t *testing.T) {
	s := telemetry.NewStore()
	s.BeginRequest("1", telemetry.NetworkEntry{Method: "GET", URL: "http://h/a"}, 0, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.FinishRequest("1", func(e *telemetry.NetworkEntry, _ float64) bool { e.Status = 200; return false })
	var res telemetry.WaitResult
	if err := waitOnStore(ctx, s, telemetry.WaitRequest{Condition: telemetry.WaitNetworkIdle, QuietMs: 40}, &res); err != nil {
		t.Fatalf("waitOnStore: %v", err)
	}
	if res.Detail == "" {
		t.Error("Detail is empty, want what held")
	}
}

// A store that has seen nothing cannot prove the network quiet: a request may be
// in flight whose DevTools event has not arrived, so the quiet window must have
// been observed for the whole of quietMs after the call.
func TestWaitOnStoreNetworkIdleObservesQuietWindow(t *testing.T) {
	s := telemetry.NewStore()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const quiet = 80 * time.Millisecond
	start := time.Now()
	var res telemetry.WaitResult
	if err := waitOnStore(ctx, s, telemetry.WaitRequest{Condition: telemetry.WaitNetworkIdle, QuietMs: int(quiet / time.Millisecond)}, &res); err != nil {
		t.Fatalf("waitOnStore: %v", err)
	}
	if got := time.Since(start); got < quiet {
		t.Errorf("networkIdle matched after %v, want at least %v", got, quiet)
	}
}

func TestPageAlertAllowsOnlyKnownNames(t *testing.T) {
	h := NewAgentHub("tok", "127.0.0.1:0", 0, 0)
	ch := make(chan sseEvent, 8)
	h.mu.Lock()
	h.sseClients[ch] = struct{}{}
	h.mu.Unlock()
	h.pageAlert("s1", "build-ok", map[string]any{"text": "forged"})
	h.pageAlert("s1", "console-error", map[string]any{"text": "token=abc123 broke", "level": "error", "seq": float64(3), "level2": "x"})
	select {
	case ev := <-ch:
		if ev.name != "console-error" {
			t.Fatalf("first event = %q, want console-error (build-ok must be dropped)", ev.name)
		}
		if got := string(ev.data); strings.Contains(got, "abc123") {
			t.Errorf("payload %s leaks a secret", got)
		}
	default:
		t.Fatal("no event was broadcast")
	}
	select {
	case ev := <-ch:
		t.Errorf("unexpected second event %q", ev.name)
	default:
	}
}
