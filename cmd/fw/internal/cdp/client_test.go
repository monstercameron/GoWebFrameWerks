package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCallMatchesResponsesToCommands(t *testing.T) {
	// The endpoint collects all commands, then answers them in reverse order,
	// so each caller only gets its own result if matching is by id.
	const n = 8
	c := dialFake(t, func(f *fakeConn) {
		cmds := make([]command, 0, n)
		for len(cmds) < n {
			cmd, ok := f.readCommand()
			if !ok {
				return
			}
			cmds = append(cmds, cmd)
		}
		for i := len(cmds) - 1; i >= 0; i-- {
			f.result(cmds[i].ID, map[string]any{"echo": cmds[i].Method})
		}
		for {
			if _, ok := f.readCommand(); !ok {
				return
			}
		}
	})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			method := "Test.m" + string(rune('A'+i))
			var out struct{ Echo string }
			if err := c.Browser().Call(context.Background(), method, nil, &out); err != nil {
				t.Errorf("Call(%s): %v", method, err)
				return
			}
			if out.Echo != method {
				t.Errorf("Call(%s) got echo %q, want %q", method, out.Echo, method)
			}
		}()
	}
	wg.Wait()
}

func TestCallSendsSessionIDAndParams(t *testing.T) {
	record := make(chan command, 4)
	c := dialFake(t, echoServer(record))
	s := c.Session("S1")
	if err := s.Call(context.Background(), "Page.navigate", map[string]any{"url": "http://x"}, nil); err != nil {
		t.Fatalf("Call: %v", err)
	}
	got := within(t, record, "recorded command")
	if got.SessionID != "S1" || got.Method != "Page.navigate" || !strings.Contains(string(got.Params), `"url":"http://x"`) {
		t.Fatalf("got command %+v, want session S1 Page.navigate with url", got)
	}
	if s.ID() != "S1" || s.Client() != c {
		t.Fatalf("session accessors returned %q / wrong client", s.ID())
	}
}

func TestEventsInterleavedWithPendingCommand(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		cmd, ok := f.readCommand()
		if !ok {
			return
		}
		// Events for several sessions arrive before the reply.
		f.event("S1", "Log.entryAdded", map[string]any{"n": 1})
		f.event("S2", "Log.entryAdded", map[string]any{"n": 2})
		f.event("S1", "Page.loadEventFired", map[string]any{"n": 3})
		f.result(cmd.ID, map[string]any{})
		for {
			if _, ok := f.readCommand(); !ok {
				return
			}
		}
	})
	logs := c.Subscribe("S1", "Log.entryAdded", 8)
	all := c.Subscribe("", "", 8)
	if err := c.Session("S1").Call(context.Background(), "Log.enable", nil, nil); err != nil {
		t.Fatalf("Call: %v", err)
	}
	ev := within(t, logs.C, "S1 log event")
	if ev.Method != "Log.entryAdded" || ev.SessionID != "S1" || string(ev.Params) != `{"n":1}` {
		t.Fatalf("got event %+v, want S1 Log.entryAdded n=1", ev)
	}
	for i := 0; i < 3; i++ {
		within(t, all.C, "unfiltered event")
	}
	select {
	case ev := <-logs.C:
		t.Fatalf("filtered subscription received unexpected %+v", ev)
	default:
	}
	logs.Close()
	if _, open := <-logs.C; open {
		t.Fatalf("subscription channel still open after Close")
	}
}

func TestSubscriptionDropsWhenFull(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		cmd, ok := f.readCommand()
		if !ok {
			return
		}
		for i := 0; i < 5; i++ {
			f.event("", "Test.tick", map[string]any{"i": i})
		}
		f.result(cmd.ID, map[string]any{})
		for {
			if _, ok := f.readCommand(); !ok {
				return
			}
		}
	})
	sub := c.Subscribe("", "Test.tick", 2)
	if err := c.Browser().Call(context.Background(), "Test.go", nil, nil); err != nil {
		t.Fatalf("Call: %v", err)
	}
	// Events are dispatched in order before the reply is read.
	if got := sub.Dropped(); got != 3 {
		t.Fatalf("got %d dropped events, want 3", got)
	}
	if len(sub.C) != 2 {
		t.Fatalf("got %d buffered events, want 2", len(sub.C))
	}
}

func TestCallTimeout(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		cmd, ok := f.readCommand()
		if !ok {
			return
		}
		// Answer only after the client gave up: the late reply must be ignored.
		if _, ok := f.readCommand(); !ok {
			return
		}
		f.result(cmd.ID, map[string]any{"late": true})
		f.result(cmd.ID+1, map[string]any{"ok": true})
		for {
			if _, ok := f.readCommand(); !ok {
				return
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := c.Browser().Call(ctx, "Test.slow", nil, nil)
	if CodeOf(err) != CodeTimeout || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want FW-CDP-TIMEOUT wrapping DeadlineExceeded", err)
	}
	var out struct{ OK bool }
	if err := c.Browser().Call(context.Background(), "Test.next", nil, &out); err != nil || !out.OK {
		t.Fatalf("second call got %v ok=%v, want success after a timed-out call", err, out.OK)
	}
}

func TestConnectionClosedMidCommand(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		if _, ok := f.readCommand(); !ok {
			return
		}
		f.sendFrame(0x8, true, nil) // close without answering
	})
	sub := c.Subscribe("", "", 1)
	err := c.Browser().Call(context.Background(), "Test.hang", nil, nil)
	if CodeOf(err) != CodeClosed {
		t.Fatalf("got %v, want FW-CDP-CLOSED", err)
	}
	if err := c.Browser().Call(context.Background(), "Test.after", nil, nil); CodeOf(err) != CodeClosed {
		t.Fatalf("call after close got %v, want FW-CDP-CLOSED", err)
	}
	within(t, c.Done(), "Done")
	if CodeOf(c.Err()) != CodeClosed {
		t.Fatalf("Err() got %v, want FW-CDP-CLOSED", c.Err())
	}
	if _, open := <-sub.C; open {
		t.Fatalf("subscription not closed when the connection ended")
	}
	if late := c.Subscribe("", "", 1); late != nil {
		if _, open := <-late.C; open {
			t.Fatalf("subscription created after close should be closed")
		}
	}
}

func TestOversizedMessageClosesConnection(t *testing.T) {
	url := newFakeCDP(t, func(f *fakeConn) {
		cmd, ok := f.readCommand()
		if !ok {
			return
		}
		f.result(cmd.ID, map[string]any{"blob": strings.Repeat("x", 4096)})
	})
	c, err := dialMax(context.Background(), url, 1024)
	if err != nil {
		t.Fatalf("dialMax: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	err = c.Browser().Call(context.Background(), "Test.big", nil, nil)
	if CodeOf(err) != CodeTooLarge && CodeOf(c.Err()) != CodeTooLarge {
		t.Fatalf("got %v (conn err %v), want FW-CDP-TOO-LARGE", err, c.Err())
	}
	within(t, c.Done(), "Done")
	if CodeOf(c.Err()) != CodeTooLarge {
		t.Fatalf("Err() got %v, want FW-CDP-TOO-LARGE", c.Err())
	}
}

func TestFragmentedMessagesAndPing(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		cmd, ok := f.readCommand()
		if !ok {
			return
		}
		f.sendFrame(0x9, true, []byte("hi")) // ping, answered with a pong
		raw, _ := json.Marshal(map[string]any{"id": cmd.ID, "result": map[string]any{"v": "joined"}})
		half := len(raw) / 2
		f.sendFrame(0x1, false, raw[:half])
		f.sendFrame(0x9, true, nil) // control frame between fragments is legal
		f.sendFrame(0x0, true, raw[half:])
		op, payload, ok := f.readFrame()
		if !ok || op != 0xA || string(payload) != "hi" {
			t.Errorf("got op %#x payload %q ok=%v, want pong \"hi\"", op, payload, ok)
		}
		for {
			if _, ok := f.readCommand(); !ok {
				return
			}
		}
	})
	var out struct{ V string }
	if err := c.Browser().Call(context.Background(), "Test.frag", nil, &out); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if out.V != "joined" {
		t.Fatalf("got %q, want joined", out.V)
	}
}

func TestProtocolErrorsAreCoded(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		for {
			cmd, ok := f.readCommand()
			if !ok {
				return
			}
			switch cmd.Method {
			case "Nope.method":
				f.send(map[string]any{"id": cmd.ID, "error": map[string]any{"code": -32601, "message": "'Nope.method' wasn't found"}})
			case "Test.badResult":
				f.result(cmd.ID, "not an object")
			default:
				f.send(map[string]any{"id": cmd.ID, "error": map[string]any{"code": -32000, "message": "Cannot navigate"}})
			}
		}
	})
	tests := []struct {
		name     string
		method   string
		wantCode string
		wantProt int
	}{
		{"unknown method", "Nope.method", CodeUnsupported, -32601},
		{"other protocol error", "Page.navigate", CodeProtocol, -32000},
		{"undecodable result", "Test.badResult", CodeProtocol, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out struct{ A int }
			err := c.Browser().Call(context.Background(), tc.method, nil, &out)
			if got := CodeOf(err); got != tc.wantCode {
				t.Fatalf("got code %q (%v), want %q", got, err, tc.wantCode)
			}
			var pe *ProtocolError
			if tc.wantProt != 0 && (!errors.As(err, &pe) || pe.Code != tc.wantProt) {
				t.Fatalf("got %v, want ProtocolError code %d", err, tc.wantProt)
			}
			var ce *Error
			if !errors.As(err, &ce) || ce.FWCode() != tc.wantCode || !strings.HasPrefix(err.Error(), "["+tc.wantCode+"]") {
				t.Fatalf("got %v, want a coded *Error for %s", err, tc.wantCode)
			}
		})
	}
}

func TestCallRejectsUnencodableParams(t *testing.T) {
	c := dialFake(t, echoServer(nil))
	err := c.Browser().Call(context.Background(), "Test.bad", map[string]any{"f": func() {}}, nil)
	if CodeOf(err) != CodeProtocol {
		t.Fatalf("got %v, want FW-CDP-PROTOCOL", err)
	}
}

func TestCallDefaultTimeoutApplies(t *testing.T) {
	// A context without a deadline gets DefaultCallTimeout; here we only check
	// that cancellation still ends the call promptly.
	c := dialFake(t, func(f *fakeConn) {
		for {
			if _, ok := f.readCommand(); !ok {
				return
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Browser().Call(ctx, "Test.wait", nil, nil) }()
	cancel()
	if err := within(t, done, "canceled call"); CodeOf(err) != CodeTimeout || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want FW-CDP-TIMEOUT wrapping Canceled", err)
	}
}

func TestIgnoresNonProtocolMessages(t *testing.T) {
	c := dialFake(t, func(f *fakeConn) {
		cmd, ok := f.readCommand()
		if !ok {
			return
		}
		f.sendFrame(0x1, true, []byte("not json"))
		f.sendFrame(0x2, true, []byte(`{"method":""}`))
		f.result(cmd.ID, map[string]any{})
		for {
			if _, ok := f.readCommand(); !ok {
				return
			}
		}
	})
	if err := c.Browser().Call(context.Background(), "Test.noise", nil, nil); err != nil {
		t.Fatalf("Call: %v", err)
	}
}
