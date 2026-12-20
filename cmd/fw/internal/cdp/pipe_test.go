package cdp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// fakePipeBrowser serves the browser side of a --remote-debugging-pipe pair:
// it reads NUL-terminated commands from in and writes replies to out.
func fakePipeBrowser(t *testing.T, in *os.File, out *os.File, reply func(c command) []byte) {
	t.Helper()
	go func() {
		defer out.Close()
		br := bufio.NewReader(in)
		for {
			raw, err := br.ReadBytes(0)
			if err != nil {
				return
			}
			var c command
			if json.Unmarshal(raw[:len(raw)-1], &c) != nil {
				return
			}
			if _, err := out.Write(append(reply(c), 0)); err != nil {
				return
			}
		}
	}()
}

// newPipeClient wires a Client to a fake pipe browser built from os.Pipe pairs.
func newPipeClient(t *testing.T, reply func(c command) []byte) *Client {
	t.Helper()
	cmdR, cmdW, err := os.Pipe()
	if err != nil {
		t.Fatalf("Pipe: %v", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatalf("Pipe: %v", err)
	}
	fakePipeBrowser(t, cmdR, outW, reply)
	c := NewPipeClient(outR, cmdW)
	t.Cleanup(func() { _ = c.Close(); _ = cmdR.Close() })
	return c
}

func TestPipeClientRoundTrip(t *testing.T) {
	big := strings.Repeat("y", 200<<10) // larger than the 64 KiB read buffer
	c := newPipeClient(t, func(c command) []byte {
		raw, _ := json.Marshal(map[string]any{"id": c.ID, "result": map[string]any{"method": c.Method, "blob": big}})
		return raw
	})
	var out struct{ Method, Blob string }
	if err := c.Browser().Call(context.Background(), "Test.pipe", nil, &out); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if out.Method != "Test.pipe" || out.Blob != big {
		t.Fatalf("got method %q and %d blob bytes, want Test.pipe and %d", out.Method, len(out.Blob), len(big))
	}
}

func TestPipeClientOversizedMessage(t *testing.T) {
	cmdR, cmdW, _ := os.Pipe()
	outR, outW, _ := os.Pipe()
	fakePipeBrowser(t, cmdR, outW, func(c command) []byte {
		raw, _ := json.Marshal(map[string]any{"id": c.ID, "result": map[string]any{"blob": strings.Repeat("z", 150<<10)}})
		return raw
	})
	c := newClient(newPipeTransport(outR, cmdW, 100<<10))
	t.Cleanup(func() { _ = c.Close(); _ = cmdR.Close() })
	err := c.Browser().Call(context.Background(), "Test.big", nil, nil)
	within(t, c.Done(), "Done")
	if CodeOf(c.Err()) != CodeTooLarge {
		t.Fatalf("call error %v, conn error %v; want FW-CDP-TOO-LARGE", err, c.Err())
	}
}

func TestPipeTransportReadWrite(t *testing.T) {
	r, w, _ := os.Pipe()
	p := newPipeTransport(r, w, 1<<10)
	if err := p.WriteMessage([]byte(`{"a":1}`)); err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}
	got, err := p.ReadMessage()
	if err != nil || string(got) != `{"a":1}` {
		t.Fatalf("ReadMessage got %q, %v; want the message back", got, err)
	}
	if err := p.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Close: %v", err)
	}
	if err := p.WriteMessage([]byte("x")); err == nil {
		t.Fatalf("WriteMessage after Close succeeded, want an error")
	}
	if _, err := p.ReadMessage(); err == nil {
		t.Fatalf("ReadMessage after Close succeeded, want an error")
	}
}
