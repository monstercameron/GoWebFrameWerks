//go:build !js || !wasm

package grpcws

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// wsTee forwards one TCP stream between a client and a server and records the
// server's WebSocket frames, so a test can see the close code the client's
// frame reader hides.
type wsTee struct {
	addr string
	done chan struct{} // closed when the server side of every connection ends
	wg   sync.WaitGroup

	mu  sync.Mutex
	rec []byte
}

func newWSTee(t *testing.T, target string) *wsTee {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	tee := &wsTee{addr: ln.Addr().String(), done: make(chan struct{})}
	var conns []net.Conn
	var cmu sync.Mutex
	tee.wg.Add(1)
	go func() {
		defer tee.wg.Done()
		client, err := ln.Accept()
		if err != nil {
			return
		}
		server, err := net.Dial("tcp", target)
		if err != nil {
			_ = client.Close()
			return
		}
		cmu.Lock()
		conns = append(conns, client, server)
		cmu.Unlock()
		tee.wg.Add(1)
		go func() {
			defer tee.wg.Done()
			_, _ = io.Copy(server, client)
			_ = server.Close()
		}()
		buf := make([]byte, 4096)
		for {
			n, err := server.Read(buf)
			if n > 0 {
				tee.mu.Lock()
				tee.rec = append(tee.rec, buf[:n]...)
				tee.mu.Unlock()
				_, _ = client.Write(buf[:n])
			}
			if err != nil {
				break
			}
		}
		close(tee.done)
		_ = client.Close()
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		cmu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		cmu.Unlock()
		tee.wg.Wait()
	})
	return tee
}

func (w *wsTee) wait(t *testing.T) {
	t.Helper()
	select {
	case <-w.done:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the server to end the connection")
	}
}

// closeCodes parses the recorded server frames (after the HTTP upgrade
// response) and returns the status code of every WebSocket close frame.
func (w *wsTee) closeCodes(t *testing.T) []int {
	t.Helper()
	w.mu.Lock()
	b := append([]byte(nil), w.rec...)
	w.mu.Unlock()
	i := bytes.Index(b, []byte("\r\n\r\n"))
	if i < 0 {
		t.Fatal("no upgrade response recorded")
	}
	b = b[i+4:]
	var codes []int
	for len(b) >= 2 {
		opcode := b[0] & 0x0f
		n := int(b[1] & 0x7f)
		b = b[2:]
		switch n {
		case 126:
			n = int(binary.BigEndian.Uint16(b))
			b = b[2:]
		case 127:
			n = int(binary.BigEndian.Uint64(b))
			b = b[8:]
		}
		if n > len(b) {
			t.Fatalf("truncated frame: need %d bytes, have %d", n, len(b))
		}
		if opcode == wsOpcodeClose && n >= 2 {
			codes = append(codes, int(binary.BigEndian.Uint16(b)))
		}
		b = b[n:]
	}
	return codes
}

func dialVia(t *testing.T, addr string) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	c, err := Dial(ctx, "ws://"+addr+"/_fw/grpc-ws")
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// TestCloseOnDeliveryDenialServer proves, with a real Server and two streams on
// one socket, that a denial closes the socket with 1008 only when the option is
// on, and that otherwise the other stream keeps working.
func TestCloseOnDeliveryDenialServer(t *testing.T) {
	tests := []struct {
		name    string
		options []ServerOption
		retire  bool
	}{
		{name: "default keeps the socket", retire: false},
		{name: "explicitly off keeps the socket", options: []ServerOption{WithCloseOnDeliveryDenial(false)}, retire: false},
		{name: "on closes the socket", options: []ServerOption{WithCloseOnDeliveryDenial(true)}, retire: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			defer assertNoGoroutineLeaks(t)
			var revoked sync.Map
			gates := map[string]chan struct{}{"a": make(chan struct{}), "b": make(chan struct{})}
			srv := NewServer(append([]ServerOption{WithDeliveryCheck(revokedCheck(&revoked), time.Second)}, tc.options...)...)
			RegisterServerStream(srv, "/t.S/Feed", StringCodec{}, StringCodec{}, func(ctx context.Context, req string, w *ServerStreamWriter[string]) error {
				select {
				case <-gates[req]:
				case <-ctx.Done():
					return ctx.Err()
				}
				return w.Send("msg-" + req)
			})
			ts, _ := startTestServer(t, srv)
			tee := newWSTee(t, strings.TrimPrefix(ts.URL, "http://"))
			client := dialVia(t, tee.addr)

			open := func(sess string) *ServerStream[string] {
				ctx := WithOutgoingMetadata(context.Background(), Pairs("x-session", sess))
				st, err := OpenServerStream(ctx, client, "/t.S/Feed", sess, Codec[string](StringCodec{}), Codec[string](StringCodec{}))
				if err != nil {
					t.Fatalf("OpenServerStream %s: %v", sess, err)
				}
				return st
			}
			a, b := open("a"), open("b")
			revoked.Store("a", true)
			close(gates["a"])
			if _, err := a.Recv(); err == nil {
				t.Fatal("revoked stream received a message, want an error")
			}

			if tc.retire {
				tee.wait(t)
				if got := tee.closeCodes(t); len(got) != 1 || got[0] != 1008 {
					t.Fatalf("close frames = %v, want [1008]", got)
				}
				close(gates["b"])
				_, err := b.Recv()
				wantCode(t, err, Unavailable)
				return
			}
			close(gates["b"])
			if got, err := b.Recv(); err != nil || got != "msg-b" {
				t.Fatalf("other stream Recv = (%q, %v), want (msg-b, nil)", got, err)
			}
			if _, err := b.Recv(); err != io.EOF {
				t.Fatalf("other stream end = %v, want io.EOF", err)
			}
			if got := tee.closeCodes(t); len(got) != 0 {
				t.Fatalf("close frames = %v, want none", got)
			}
		})
	}
}

// TestCloseOnDeliveryDenialClosesOnce denies several streams of one socket at
// the same time and expects exactly one 1008 close frame.
func TestCloseOnDeliveryDenialClosesOnce(t *testing.T) {
	defer assertNoGoroutineLeaks(t)
	var revoked sync.Map
	gate := make(chan struct{})
	srv := NewServer(WithCloseOnDeliveryDenial(true), WithDeliveryCheck(revokedCheck(&revoked), time.Second))
	RegisterServerStream(srv, "/t.S/Feed", StringCodec{}, StringCodec{}, func(ctx context.Context, req string, w *ServerStreamWriter[string]) error {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
		return w.Send("msg-" + req)
	})
	ts, _ := startTestServer(t, srv)
	tee := newWSTee(t, strings.TrimPrefix(ts.URL, "http://"))
	client := dialVia(t, tee.addr)

	const n = 8
	streams := make([]*ServerStream[string], n)
	for i := range streams {
		ctx := WithOutgoingMetadata(context.Background(), Pairs("x-session", "s"))
		st, err := OpenServerStream(ctx, client, "/t.S/Feed", "x", Codec[string](StringCodec{}), Codec[string](StringCodec{}))
		if err != nil {
			t.Fatalf("OpenServerStream %d: %v", i, err)
		}
		streams[i] = st
	}
	revoked.Store("s", true)
	close(gate)
	tee.wait(t)
	if got := tee.closeCodes(t); len(got) != 1 || got[0] != 1008 {
		t.Fatalf("close frames = %v, want exactly [1008]", got)
	}
	for i, st := range streams {
		if _, err := st.Recv(); err == nil {
			t.Fatalf("stream %d Recv succeeded after the socket closed", i)
		}
	}
}

// TestCloseOnDeliveryDenialProxies runs the same two-stream scenario through
// UpstreamProxy and a routed proxy.
func TestCloseOnDeliveryDenialProxies(t *testing.T) {
	flavors := []struct {
		name  string
		build func(u *proxyUpstream, opts ...ServerOption) http.Handler
	}{
		{"upstream proxy", func(u *proxyUpstream, opts ...ServerOption) http.Handler {
			return NewUpstreamProxy("http://"+u.addr, nil, opts...)
		}},
		{"routed proxy", func(u *proxyUpstream, opts ...ServerOption) http.Handler {
			return NewRoutedUpstreamProxy("", nil,
				WithProxyRoutes(map[string]string{"/t.S/Echo": "http://" + u.addr}, true),
				WithProxyServerOptions(opts...))
		}},
	}
	for _, fl := range flavors {
		for _, retire := range []bool{false, true} {
			name := fl.name + " default"
			if retire {
				name = fl.name + " on"
			}
			t.Run(name, func(t *testing.T) {
				defer assertNoGoroutineLeaks(t)
				u := newProxyUpstream(t, nil)
				var revoked sync.Map
				opts := []ServerOption{WithDeliveryCheck(revokedCheck(&revoked), time.Second)}
				if retire {
					opts = append(opts, WithCloseOnDeliveryDenial(true))
				}
				mux := http.NewServeMux()
				mux.Handle("/_fw/grpc-ws", fl.build(u, opts...))
				ts := httptest.NewServer(mux)
				t.Cleanup(ts.Close)
				tee := newWSTee(t, strings.TrimPrefix(ts.URL, "http://"))
				client := dialVia(t, tee.addr)

				a, b := openEcho(t, client, "a"), openEcho(t, client, "b")
				waitSignal(t, u.startedCh("a"), "upstream start a")
				waitSignal(t, u.startedCh("b"), "upstream start b")
				echoOnce(t, a, "warm")
				echoOnce(t, b, "warm")
				revoked.Store("a", true)
				_ = a.Send("queued")
				if _, err := a.Recv(); err == nil {
					t.Fatal("revoked stream received a message, want an error")
				}
				if retire {
					tee.wait(t)
					if got := tee.closeCodes(t); len(got) != 1 || got[0] != 1008 {
						t.Fatalf("close frames = %v, want [1008]", got)
					}
					_, err := b.Recv()
					wantCode(t, err, Unavailable)
					return
				}
				finishClean(t, b)
				if got := tee.closeCodes(t); len(got) != 0 {
					t.Fatalf("close frames = %v, want none", got)
				}
			})
		}
	}
}
