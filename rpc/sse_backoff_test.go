//go:build !js || !wasm

package rpc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestSSEReconnectDelay(t *testing.T) {
	tests := []struct {
		name  string
		retry time.Duration
		empty int
		want  time.Duration
	}{
		{"zero retry is floored", 0, 0, 100 * time.Millisecond},
		{"small retry is floored", 10 * time.Millisecond, 1, 100 * time.Millisecond},
		{"first empty uses retry", time.Second, 1, time.Second},
		{"second empty doubles", time.Second, 2, 2 * time.Second},
		{"third empty quadruples", time.Second, 3, 4 * time.Second},
		{"capped at 30s", 3 * time.Second, 7, 30 * time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sseReconnectDelay(tc.retry, tc.empty); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRunSSEBackoffResetAndGiveUp(t *testing.T) {
	cur := &sseCursor{retry: time.Second}
	var delays []time.Duration
	sleepRec := func(_ context.Context, d time.Duration) bool {
		delays = append(delays, d)
		return true
	}

	// Two empty connections, then one that delivers an event, then empties until giving up.
	script := []bool{false, false, true}
	calls := 0
	boom := errors.New("boom")
	var gotErr error
	runSSE(context.Background(), cur, func() bool {
		calls++
		if calls <= len(script) {
			cur.delivered = script[calls-1]
		}
		cur.lastErr = boom
		return true
	}, sleepRec, func(err error) { gotErr = err })

	want := []time.Duration{time.Second, 2 * time.Second, time.Second, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second}
	if !slices.Equal(delays, want) {
		t.Fatalf("delays = %v, want %v", delays, want)
	}
	if calls != 3+maxSSEEmptyConns {
		t.Fatalf("connections = %d, want %d", calls, 3+maxSSEEmptyConns)
	}
	if !errors.Is(gotErr, boom) {
		t.Fatalf("onErr got %v, want the last connection error", gotErr)
	}
}

func TestRunSSEStopsWhenContextCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cur := &sseCursor{retry: 10 * time.Second}
		calls := 0
		done := make(chan struct{})
		go func() {
			defer close(done)
			runSSE(ctx, cur, func() bool { calls++; return true }, sleepSSERetry, func(err error) {
				t.Errorf("unexpected error: %v", err)
			})
		}()
		synctest.Wait()
		cancel()
		<-done
		if calls != 1 {
			t.Fatalf("connections = %d, want 1 (cancel must stop the wait at once)", calls)
		}
	})
}
