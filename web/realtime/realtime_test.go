//go:build !js || !wasm

package realtime

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"testing"
	"testing/synctest"
	"time"
)

func TestConnStateString(t *testing.T) {
	cases := []struct {
		state ConnState
		want  string
	}{
		{Connecting, "Connecting"},
		{Open, "Open"},
		{Reconnecting, "Reconnecting"},
		{Closed, "Closed"},
		{ConnState(99), "Unknown"},
	}
	for _, tc := range cases {
		if got := tc.state.String(); got != tc.want {
			t.Errorf("ConnState(%d).String() = %q, want %q", tc.state, got, tc.want)
		}
	}
}

func TestBackoffDelay(t *testing.T) {
	init := 100 * time.Millisecond
	maxD := 1000 * time.Millisecond

	if got := BackoffDelay(0, init, maxD, 0.2, 0.5); got != 0 {
		t.Fatalf("BackoffDelay(attempt=0) = %v, want 0", got)
	}
	// With randUnit=0.5, scale is 1.0 (zero jitter offset).
	if got := BackoffDelay(1, init, maxD, 0.2, 0.5); got != 100*time.Millisecond {
		t.Fatalf("attempt 1 = %v, want 100ms", got)
	}
	if got := BackoffDelay(2, init, maxD, 0.2, 0.5); got != 200*time.Millisecond {
		t.Fatalf("attempt 2 = %v, want 200ms", got)
	}
	if got := BackoffDelay(10, init, maxD, 0.2, 0.5); got != maxD {
		t.Fatalf("attempt 10 = %v, want %v", got, maxD)
	}
	// Jitter bounds: randUnit=0 -> 0.8x, randUnit=1 -> 1.2x
	if got := BackoffDelay(1, init, maxD, 0.2, 0.0); got != 80*time.Millisecond {
		t.Fatalf("attempt 1 min jitter = %v, want 80ms", got)
	}
	if got := BackoffDelay(1, init, maxD, 0.2, 1.0); got != 120*time.Millisecond {
		t.Fatalf("attempt 1 max jitter = %v, want 120ms", got)
	}
}

func TestWebSocketClientLifecycle(t *testing.T) {
	before := runtime.NumGoroutine()
	ctx := context.Background()

	if _, err := DialWebSocket(ctx, "", WebSocketOptions{}); !errors.Is(err, ErrInvalidURL) {
		t.Fatalf("empty URL err = %v, want ErrInvalidURL", err)
	}
	if _, err := DialWebSocket(ctx, "javascript:alert(1)", WebSocketOptions{}); !errors.Is(err, ErrInvalidURL) {
		t.Fatalf("javascript URL err = %v, want ErrInvalidURL", err)
	}

	ws, err := DialWebSocket(ctx, "wss://example.com/ws", WebSocketOptions{
		InitialBackoff: 100 * time.Millisecond,
		MaxBackoff:     400 * time.Millisecond,
		MaxRetries:     2,
		JitterFactor:   0.2,
	})
	if err != nil {
		t.Fatalf("DialWebSocket err = %v, want nil", err)
	}
	defer func() { _ = ws.Close() }()

	if ws.State() != Open {
		t.Fatalf("initial State() = %v, want Open", ws.State())
	}

	var states []ConnState
	ws.OnStateChange(func(s ConnState) {
		states = append(states, s)
	})

	var msgs [][]byte
	ws.OnMessage(func(b []byte) {
		msgs = append(msgs, b)
	})

	if err := ws.Send(ctx, []byte{1, 2, 3}); err != nil {
		t.Fatalf("Send err = %v, want nil", err)
	}
	if err := ws.SendText(ctx, "hello"); err != nil {
		t.Fatalf("SendText err = %v, want nil", err)
	}
	frames := ws.SentFrames()
	if len(frames) != 2 || !bytes.Equal(frames[0], []byte{1, 2, 3}) || string(frames[1]) != "hello" {
		t.Fatalf("SentFrames = %v, want [[1 2 3] hello]", frames)
	}

	ws.InjectMessage([]byte("server-msg"))
	if len(msgs) != 1 || string(msgs[0]) != "server-msg" {
		t.Fatalf("msgs = %q, want [server-msg]", msgs)
	}

	// Disconnect -> Reconnecting -> Reconnect -> Open
	d1 := ws.SimulateDisconnect(0.5)
	if d1 != 100*time.Millisecond || ws.State() != Reconnecting {
		t.Fatalf("after disconnect 1: delay=%v state=%v, want 100ms, Reconnecting", d1, ws.State())
	}
	if err := ws.SendText(ctx, "while-reconnecting"); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("SendText while Reconnecting err = %v, want ErrNotOpen", err)
	}
	ws.SimulateReconnect()
	if ws.State() != Open {
		t.Fatalf("after reconnect: state=%v, want Open", ws.State())
	}

	// Exceed MaxRetries (2) -> Closed
	_ = ws.SimulateDisconnect(0.5)   // attempt 1
	_ = ws.SimulateDisconnect(0.5)   // attempt 2
	d3 := ws.SimulateDisconnect(0.5) // attempt 3 > MaxRetries(2)
	if d3 != 0 || ws.State() != Closed {
		t.Fatalf("after max retries: delay=%v state=%v, want 0, Closed", d3, ws.State())
	}
	if err := ws.Send(ctx, []byte("closed")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Send after Closed err = %v, want ErrClosed", err)
	}

	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines leaked: before=%d, after=%d", before, after)
	}
}

func TestEventSourceClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())

		if _, err := OpenEventSource(ctx, "data:text/plain,hi", EventSourceOptions{}); !errors.Is(err, ErrInvalidURL) {
			t.Fatalf("data URL err = %v, want ErrInvalidURL", err)
		}

		es, err := OpenEventSource(ctx, "/events", EventSourceOptions{WithCredentials: true})
		if err != nil {
			t.Fatalf("OpenEventSource err = %v, want nil", err)
		}

		var got []Event
		es.OnEvent("", func(ev Event) { got = append(got, ev) })
		es.OnEvent("tick", func(ev Event) { got = append(got, ev) })

		var gotErr error
		es.OnError(func(err error) { gotErr = err })

		es.Emit(Event{Data: "hello", ID: "42"})
		es.Emit(Event{Type: "tick", Data: "tock", ID: "43"})
		es.EmitError(errors.New("stream drop"))

		if es.LastEventID() != "43" {
			t.Fatalf("LastEventID = %q, want %q", es.LastEventID(), "43")
		}
		if len(got) != 2 || got[0].Type != "message" || got[1].Type != "tick" {
			t.Fatalf("got events = %+v", got)
		}
		if gotErr == nil || gotErr.Error() != "stream drop" {
			t.Fatalf("gotErr = %v, want stream drop", gotErr)
		}

		cancel()
		synctest.Wait()
		// Emitting after cancel/close must be ignored.
		es.Emit(Event{Data: "ignored", ID: "99"})
		if es.LastEventID() != "43" {
			t.Fatalf("LastEventID after close = %q, want 43", es.LastEventID())
		}
	})
}

func TestBroadcastBus(t *testing.T) {
	before := runtime.NumGoroutine()
	ctx := context.Background()

	if _, err := OpenChannel(ctx, ""); !errors.Is(err, ErrInvalidChannel) {
		t.Fatalf("OpenChannel(\"\") err = %v, want ErrInvalidChannel", err)
	}

	hub := NewBroadcastHub()
	b1, err := OpenChannelWithHub(ctx, hub, "room-1")
	if err != nil {
		t.Fatalf("OpenChannelWithHub b1 err = %v", err)
	}
	b2, err := OpenChannelWithHub(ctx, hub, "room-1")
	if err != nil {
		t.Fatalf("OpenChannelWithHub b2 err = %v", err)
	}
	defer func() {
		_ = b1.Close()
		_ = b2.Close()
	}()

	var got1, got2 [][]byte
	b1.OnMessage(func(b []byte) { got1 = append(got1, b) })
	b2.OnMessage(func(b []byte) { got2 = append(got2, b) })

	if err := b1.Post([]byte("sync-state")); err != nil {
		t.Fatalf("b1.Post err = %v", err)
	}
	// Sender must NOT receive its own broadcast; peer b2 must receive it.
	if len(got1) != 0 {
		t.Fatalf("sender b1 received %d messages, want 0", len(got1))
	}
	if len(got2) != 1 || string(got2[0]) != "sync-state" {
		t.Fatalf("peer b2 received %q, want [sync-state]", got2)
	}

	if err := b2.Close(); err != nil {
		t.Fatalf("b2.Close err = %v", err)
	}
	if err := b2.Post([]byte("after-close")); !errors.Is(err, ErrClosed) {
		t.Fatalf("b2.Post after close err = %v, want ErrClosed", err)
	}

	// Also verify default OpenChannel works cleanly.
	b3, err := OpenChannel(ctx, "global-test")
	if err != nil {
		t.Fatalf("OpenChannel err = %v", err)
	}
	_ = b3.Close()

	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines leaked: before=%d, after=%d", before, after)
	}
}
