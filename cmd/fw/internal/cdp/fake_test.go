package cdp

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// command is a decoded client command as the fake endpoint sees it.
type command struct {
	ID        int64           `json:"id"`
	SessionID string          `json:"sessionId"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
}

// errorf is the part of *testing.T the fake endpoint reports problems through,
// so the same code can run inside a helper process that has no *testing.T.
type errorf interface {
	Errorf(format string, args ...any)
}

// fakeConn is the server end of one WebSocket connection.
type fakeConn struct {
	t    errorf
	conn net.Conn
	br   *bufio.Reader
}

// readCommand returns the next command from the client, or false when the
// client closed the connection.
func (f *fakeConn) readCommand() (command, bool) {
	for {
		op, payload, ok := f.readFrame()
		if !ok || op == 0x8 {
			return command{}, false
		}
		if op != 0x1 {
			continue
		}
		var c command
		if err := json.Unmarshal(payload, &c); err != nil {
			f.t.Errorf("fake endpoint got non-JSON %q: %v", payload, err)
			return command{}, false
		}
		return c, true
	}
}

func (f *fakeConn) readFrame() (byte, []byte, bool) {
	var hdr [2]byte
	if _, err := io.ReadFull(f.br, hdr[:]); err != nil {
		return 0, nil, false
	}
	n := uint64(hdr[1] & 0x7F)
	switch n {
	case 126:
		var e [2]byte
		if _, err := io.ReadFull(f.br, e[:]); err != nil {
			return 0, nil, false
		}
		n = uint64(binary.BigEndian.Uint16(e[:]))
	case 127:
		var e [8]byte
		if _, err := io.ReadFull(f.br, e[:]); err != nil {
			return 0, nil, false
		}
		n = binary.BigEndian.Uint64(e[:])
	}
	var mask [4]byte
	if hdr[1]&0x80 != 0 {
		if _, err := io.ReadFull(f.br, mask[:]); err != nil {
			return 0, nil, false
		}
	} else {
		f.t.Errorf("client frame was not masked")
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(f.br, payload); err != nil {
		return 0, nil, false
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return hdr[0] & 0x0F, payload, true
}

// sendFrame writes one unmasked server frame.
func (f *fakeConn) sendFrame(op byte, fin bool, payload []byte) {
	b0 := op
	if fin {
		b0 |= 0x80
	}
	hdr := []byte{b0}
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		var e [8]byte
		binary.BigEndian.PutUint64(e[:], uint64(n))
		hdr = append(hdr, 127)
		hdr = append(hdr, e[:]...)
	}
	_, _ = f.conn.Write(append(hdr, payload...))
}

// send marshals v as one text message.
func (f *fakeConn) send(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		f.t.Errorf("marshal fake message: %v", err)
		return
	}
	f.sendFrame(0x1, true, raw)
}

func (f *fakeConn) result(id int64, result any) {
	f.send(map[string]any{"id": id, "result": result})
}

func (f *fakeConn) event(sessionID, method string, params any) {
	m := map[string]any{"method": method, "params": params}
	if sessionID != "" {
		m["sessionId"] = sessionID
	}
	f.send(m)
}

// fakeHandler upgrades each request to WebSocket and runs serve on the connection.
func fakeHandler(rep errorf, serve func(f *fakeConn)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			rep.Errorf("response writer cannot hijack")
			return
		}
		conn, brw, err := hj.Hijack()
		if err != nil {
			rep.Errorf("hijack: %v", err)
			return
		}
		defer conn.Close()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + wsGUID))
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n")
		_ = brw.Flush()
		serve(&fakeConn{t: rep, conn: conn, br: brw.Reader})
	})
}

// newFakeCDP starts a loopback WebSocket endpoint that runs serve for each
// connection and returns its ws:// URL.
func newFakeCDP(t *testing.T, serve func(f *fakeConn)) string {
	t.Helper()
	srv := httptest.NewServer(fakeHandler(t, serve))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/devtools/browser/fake"
}

// dialFake connects a Client to serve and closes it on cleanup.
func dialFake(t *testing.T, serve func(f *fakeConn)) *Client {
	t.Helper()
	c, err := Dial(context.Background(), newFakeCDP(t, serve))
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// echoServer answers every command with {"method": <method>} and records it.
func echoServer(record chan<- command) func(f *fakeConn) {
	return func(f *fakeConn) {
		for {
			c, ok := f.readCommand()
			if !ok {
				return
			}
			if record != nil {
				record <- c
			}
			f.result(c.ID, map[string]any{"method": c.Method})
		}
	}
}

// within fails the test when ch does not produce a value soon; it replaces
// sleeping while an asynchronous event arrives.
func within[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}
