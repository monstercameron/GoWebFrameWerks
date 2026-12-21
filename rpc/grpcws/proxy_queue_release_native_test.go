//go:build !js || !wasm

package grpcws

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	holdMsgBytes  = 32 << 10
	holdMsgCount  = 16
	holdQueuedMin = 256 << 10
)

// holdUpstream is an h2c gRPC upstream with a small receive window. Calls whose
// X-Session starts with "hold" never read their request body, so the proxy
// keeps what the client sends in its own queue; every other call echoes.
type holdUpstream struct {
	addr string

	mu        sync.Mutex
	cancelled map[string]chan struct{}
}

func (u *holdUpstream) cancelledCh(sess string) chan struct{} {
	u.mu.Lock()
	defer u.mu.Unlock()
	ch, ok := u.cancelled[sess]
	if !ok {
		ch = make(chan struct{})
		u.cancelled[sess] = ch
	}
	return ch
}

func newHoldUpstream(t *testing.T) *holdUpstream {
	t.Helper()
	u := &holdUpstream{cancelled: map[string]chan struct{}{}}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := r.Header.Get("X-Session")
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Add("Trailer", "Grpc-Status")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		if strings.HasPrefix(sess, "hold") {
			<-r.Context().Done()
			close(u.cancelledCh(sess))
			return
		}
		for {
			var hdr [lpmHeaderSize]byte
			if _, err := io.ReadFull(r.Body, hdr[:]); err != nil {
				break
			}
			body := make([]byte, uint32BE(hdr[1:5]))
			if _, err := io.ReadFull(r.Body, body); err != nil {
				break
			}
			out, _ := EncodeLPM(body, false)
			if _, err := w.Write(out); err != nil {
				break
			}
			w.(http.Flusher).Flush()
		}
		w.Header().Set("Grpc-Status", "0")
	})
	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	srv := &http.Server{
		Handler:   handler,
		Protocols: &protos,
		HTTP2:     &http.HTTP2Config{MaxReceiveBufferPerStream: 65535, MaxReceiveBufferPerConnection: 1 << 20},
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	u.addr = ln.Addr().String()
	return u
}

// routedHold serves one routed proxy built with WithProxyServerOptions and
// returns it with its WebSocket URL.
func routedHold(t *testing.T, u *holdUpstream, opts ...ServerOption) (*UpstreamProxy, string) {
	t.Helper()
	h := NewRoutedUpstreamProxy("", nil,
		WithProxyRoutes(map[string]string{"/t.S/Echo": "http://" + u.addr}, true),
		WithProxyServerOptions(opts...))
	proxy := h.(*UpstreamProxy)
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", proxy)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return proxy, "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws"
}

func dialHold(t *testing.T, url string) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	c, err := Dial(ctx, url)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// sendHold sends n messages of holdMsgBytes on st.
func sendHold(t *testing.T, st *BidiStream[string, string], n int) {
	t.Helper()
	msg := strings.Repeat("x", holdMsgBytes)
	for i := 0; i < n; i++ {
		if err := st.Send(msg); err != nil {
			t.Fatalf("Send %d: %v", i, err)
		}
	}
}

// waitBudget polls until cond holds for b or a deadline passes.
func waitBudget(t *testing.T, what string, cond func() bool) {
	t.Helper()
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for !cond() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// TestRoutedProxyQueueCreditRelease holds bytes queued in a real routed proxy
// and ends the stream by a client RESET frame, by client context cancellation
// and by Drain. The app budget and the socket cap return to zero each time and
// an unrelated stream on the same socket still completes.
func TestRoutedProxyQueueCreditRelease(t *testing.T) {
	tests := []struct {
		name string
		end  func(t *testing.T, proxy *UpstreamProxy, st *BidiStream[string, string], cancel context.CancelFunc)
	}{
		{name: "client reset frame", end: func(t *testing.T, _ *UpstreamProxy, st *BidiStream[string, string], _ context.CancelFunc) {
			if err := st.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		}},
		{name: "client cancel", end: func(_ *testing.T, _ *UpstreamProxy, _ *BidiStream[string, string], cancel context.CancelFunc) {
			cancel()
		}},
		{name: "drain", end: func(t *testing.T, proxy *UpstreamProxy, _ *BidiStream[string, string], _ context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel() // grace period already over: Drain cancels the active calls
			if err := proxy.Drain(ctx); err == nil {
				t.Fatalf("Drain = nil, want the expired context error")
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u := newHoldUpstream(t)
			app := NewQueueBudget(8 << 20)
			proxy, url := routedHold(t, u, WithQueueBudget(app), WithMaxSocketQueueBytes(4<<20), WithMaxStreamQueueBytes(2<<20))
			c := dialHold(t, url)

			holdCtx, cancel := context.WithCancel(WithOutgoingMetadata(context.Background(), Pairs("x-session", "hold")))
			t.Cleanup(cancel)
			held, err := OpenBidiStream(holdCtx, c, "/t.S/Echo", Codec[string](StringCodec{}), Codec[string](StringCodec{}))
			if err != nil {
				t.Fatalf("OpenBidiStream: %v", err)
			}
			t.Cleanup(func() { _ = held.Close() })
			other := openEcho(t, c, "ok")
			sendHold(t, held, holdMsgCount)
			waitBudget(t, "queued bytes in the proxy", func() bool { return app.QueuedBytes() >= holdQueuedMin })
			echoOnce(t, other, "while held")

			tc.end(t, proxy, held, cancel)

			waitBudget(t, "queue credit release", func() bool { return app.QueuedBytes() == 0 })
			if tc.name != "drain" {
				waitSignal(t, u.cancelledCh("hold"), "upstream cancellation of the held call")
				finishClean(t, other)
			}
			if got := app.QueuedBytes(); got != 0 {
				t.Fatalf("QueuedBytes = %d, want 0", got)
			}
		})
	}
}

// TestRoutedProxySocketBoundsAcrossLiveSockets runs two live sockets on one
// routed proxy and one app budget. The first socket hits its own byte cap and
// loses the offending stream, while the second socket keeps its held stream and
// keeps echoing, and the app total stays under what the first socket alone
// would have queued without a cap.
func TestRoutedProxySocketBoundsAcrossLiveSockets(t *testing.T) {
	const socketCap = 256 << 10
	u := newHoldUpstream(t)
	app := NewQueueBudget(8 << 20)
	_, url := routedHold(t, u, WithQueueBudget(app), WithMaxSocketQueueBytes(socketCap), WithMaxStreamQueueBytes(2<<20))
	c1, c2 := dialHold(t, url), dialHold(t, url)

	b := openEcho(t, c2, "hold-b")
	okB := openEcho(t, c2, "ok-b")
	sendHold(t, b, 6)
	waitBudget(t, "socket 2 queued bytes", func() bool { return app.QueuedBytes() >= 64<<10 })

	aCtx, aCancel := context.WithTimeout(WithOutgoingMetadata(context.Background(), Pairs("x-session", "hold-a")), 5*time.Second)
	t.Cleanup(aCancel)
	a, err := OpenBidiStream(aCtx, c1, "/t.S/Echo", Codec[string](StringCodec{}), Codec[string](StringCodec{}))
	if err != nil {
		t.Fatalf("OpenBidiStream: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	okA := openEcho(t, c1, "ok-a")
	msg := strings.Repeat("x", holdMsgBytes)
	for i := 0; i < holdMsgCount; i++ {
		if err := a.Send(msg); err != nil {
			wantCode(t, err, ResourceExhausted) // the proxy already aborted the stream
			break
		}
	}
	_, err = a.Recv()
	wantCode(t, err, ResourceExhausted)

	// Socket 2 still holds its own bytes and flows; socket 1's other stream too.
	waitBudget(t, "socket 1 credit release", func() bool { return app.QueuedBytes() <= socketCap })
	if got := app.QueuedBytes(); got == 0 {
		t.Fatalf("QueuedBytes after socket 1 was capped = 0, want the socket 2 bytes to stay queued")
	}
	echoOnce(t, okB, "socket two")
	echoOnce(t, okA, "socket one")
	if peak := app.PeakQueuedBytes(); peak > 2*socketCap {
		t.Fatalf("PeakQueuedBytes = %d, want <= %d: one socket exceeded its cap", peak, 2*socketCap)
	}

	if err := c2.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitSignal(t, u.cancelledCh("hold-b"), "upstream cancellation of the held stream")
	waitBudget(t, "queue credit release", func() bool { return app.QueuedBytes() == 0 })
}
