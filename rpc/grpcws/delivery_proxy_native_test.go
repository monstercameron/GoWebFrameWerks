//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// proxyUpstream is an in-process h2c gRPC echo server that records, per
// X-Session value, when a call started and when its request was canceled.
type proxyUpstream struct {
	addr string
	gate chan struct{} // when non-nil, echoes wait for it

	mu        sync.Mutex
	started   map[string]chan struct{}
	cancelled map[string]chan struct{}
}

func (u *proxyUpstream) signal(m map[string]chan struct{}, sess string) chan struct{} {
	u.mu.Lock()
	defer u.mu.Unlock()
	ch, ok := m[sess]
	if !ok {
		ch = make(chan struct{})
		m[sess] = ch
	}
	return ch
}

func (u *proxyUpstream) startedCh(sess string) chan struct{}   { return u.signal(u.started, sess) }
func (u *proxyUpstream) cancelledCh(sess string) chan struct{} { return u.signal(u.cancelled, sess) }

func newProxyUpstream(t *testing.T, gate chan struct{}) *proxyUpstream {
	t.Helper()
	u := &proxyUpstream{gate: gate, started: map[string]chan struct{}{}, cancelled: map[string]chan struct{}{}}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := r.Header.Get("X-Session")
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Add("Trailer", "Grpc-Status")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(u.startedCh(sess))
		for {
			var hdr [lpmHeaderSize]byte
			if _, err := io.ReadFull(r.Body, hdr[:]); err != nil {
				break
			}
			body := make([]byte, uint32BE(hdr[1:5]))
			if _, err := io.ReadFull(r.Body, body); err != nil {
				break
			}
			if u.gate != nil {
				select {
				case <-u.gate:
				case <-r.Context().Done():
				}
			}
			out, _ := EncodeLPM(body, false)
			if _, err := w.Write(out); err != nil {
				break
			}
			w.(http.Flusher).Flush()
		}
		if r.Context().Err() != nil {
			close(u.cancelledCh(sess))
		}
		w.Header().Set("Grpc-Status", "0")
	})
	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	srv := &http.Server{Handler: handler, Protocols: &protos}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	u.addr = ln.Addr().String()
	return u
}

func waitSignal(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// proxyHarness serves an UpstreamProxy with opts in front of u and returns a
// connected client.
func proxyHarness(t *testing.T, u *proxyUpstream, opts ...ServerOption) (*Client, *UpstreamProxy) {
	t.Helper()
	proxy := NewUpstreamProxy("http://"+u.addr, nil, opts...).(*UpstreamProxy)
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", proxy)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	client, err := Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/_fw/grpc-ws")
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, proxy
}

func openEcho(t *testing.T, c *Client, sess string) *BidiStream[string, string] {
	t.Helper()
	ctx := WithOutgoingMetadata(context.Background(), Pairs("x-session", sess))
	st, err := OpenBidiStream(ctx, c, "/t.S/Echo", Codec[string](StringCodec{}), Codec[string](StringCodec{}))
	if err != nil {
		t.Fatalf("OpenBidiStream %s: %v", sess, err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func echoOnce(t *testing.T, st *BidiStream[string, string], msg string) {
	t.Helper()
	if err := st.Send(msg); err != nil {
		t.Fatalf("Send %q: %v", msg, err)
	}
	got, err := st.Recv()
	if err != nil || got != msg {
		t.Fatalf("echo = (%q, %v), want (%q, nil)", got, err, msg)
	}
}

func revokedCheck(revoked *sync.Map) DeliveryCheckFunc {
	return func(ctx context.Context, _ *StreamInfo) error {
		md, _ := IncomingMetadata(ctx)
		for _, sess := range md.Get("x-session") {
			if _, gone := revoked.Load(sess); gone {
				return errors.New("session rotated")
			}
		}
		return nil
	}
}

func finishClean(t *testing.T, st *BidiStream[string, string]) {
	t.Helper()
	echoOnce(t, st, "still-alive")
	if err := st.CloseSend(); err != nil {
		t.Fatalf("CloseSend: %v", err)
	}
	if _, err := st.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("final Recv = %v, want io.EOF", err)
	}
}

// TestProxyDeliveryCheckDeniesOneCall covers both delivery points: a denied
// request message queued toward upstream, and a denied response message.
func TestProxyDeliveryCheckDeniesOneCall(t *testing.T) {
	tests := []struct {
		name string
		gate bool // hold upstream echoes until after the revocation
	}{
		{name: "request message queued toward upstream"},
		{name: "response message sent to client", gate: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gate chan struct{}
			if tc.gate {
				gate = make(chan struct{})
			}
			u := newProxyUpstream(t, gate)
			var revoked sync.Map
			budget := NewQueueBudget(1 << 20)
			client, _ := proxyHarness(t, u, WithQueueBudget(budget), WithDeliveryCheck(revokedCheck(&revoked), time.Second))
			a, b := openEcho(t, client, "a"), openEcho(t, client, "b")
			waitSignal(t, u.startedCh("a"), "upstream start a")
			waitSignal(t, u.startedCh("b"), "upstream start b")

			if tc.gate {
				if err := a.Send("one"); err != nil {
					t.Fatalf("Send: %v", err)
				}
				if err := b.Send("one"); err != nil {
					t.Fatalf("Send: %v", err)
				}
				revoked.Store("a", true)
				close(gate)
				if got, err := b.Recv(); err != nil || got != "one" {
					t.Fatalf("parallel Recv = (%q, %v), want (one, nil)", got, err)
				}
			} else {
				echoOnce(t, a, "warm")
				echoOnce(t, b, "warm")
				revoked.Store("a", true)
				for i := 0; i < 3; i++ {
					// A send that races the denial may see it already.
					if err := a.Send("queued"); err != nil {
						wantCode(t, err, PermissionDenied)
						break
					}
				}
			}

			_, err := a.Recv()
			wantCode(t, err, PermissionDenied)
			waitSignal(t, u.cancelledCh("a"), "upstream cancellation of a")
			if !tc.gate {
				if got := budget.QueuedBytes(); got != 0 {
					t.Fatalf("QueuedBytes = %d, want 0", got)
				}
			}
			if !tc.gate {
				finishClean(t, b)
			} else if err := b.CloseSend(); err != nil {
				t.Fatalf("CloseSend: %v", err)
			} else if _, err := b.Recv(); !errors.Is(err, io.EOF) {
				t.Fatalf("parallel call end = %v, want io.EOF", err)
			}
			if got := budget.QueuedBytes(); got != 0 {
				t.Fatalf("QueuedBytes at end = %d, want 0", got)
			}
		})
	}
}

func TestProxyDeliveryCheckDeadline(t *testing.T) {
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	tests := []struct {
		name  string
		check DeliveryCheckFunc
	}{
		{"cooperative check", func(ctx context.Context, _ *StreamInfo) error { <-ctx.Done(); return nil }},
		{"check ignoring its context", func(context.Context, *StreamInfo) error { <-stuck; return nil }},
		{"check panics", func(context.Context, *StreamInfo) error { panic("boom") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u := newProxyUpstream(t, nil)
			budget := NewQueueBudget(1 << 20)
			check := func(ctx context.Context, info *StreamInfo) error {
				md, _ := IncomingMetadata(ctx)
				if len(md.Get("x-session")) == 1 && md.Get("x-session")[0] == "slow" {
					return tc.check(ctx, info)
				}
				return nil
			}
			client, _ := proxyHarness(t, u, WithQueueBudget(budget), WithDeliveryCheck(check, 20*time.Millisecond))
			slow, fast := openEcho(t, client, "slow"), openEcho(t, client, "fast")
			waitSignal(t, u.startedCh("slow"), "upstream start slow")
			if err := slow.Send("x"); err != nil {
				t.Fatalf("Send: %v", err)
			}
			_, err := slow.Recv()
			wantCode(t, err, PermissionDenied)
			waitSignal(t, u.cancelledCh("slow"), "upstream cancellation of slow")
			finishClean(t, fast)
			if got := budget.QueuedBytes(); got != 0 {
				t.Fatalf("QueuedBytes = %d, want 0", got)
			}
		})
	}
}

func TestProxyDeliveryCheckCancelWhilePending(t *testing.T) {
	u := newProxyUpstream(t, nil)
	entered := make(chan struct{})
	ctxErr := make(chan error, 1)
	check := func(ctx context.Context, _ *StreamInfo) error {
		close(entered)
		<-ctx.Done()
		ctxErr <- ctx.Err()
		return nil
	}
	budget := NewQueueBudget(1 << 20)
	client, proxy := proxyHarness(t, u, WithQueueBudget(budget), WithDeliveryCheck(check, time.Minute))
	results := make(chan Code, 1)
	proxy.complete = func(_ context.Context, _ ProxyCall, r ProxyResult) { results <- r.Code }

	st := openEcho(t, client, "c")
	waitSignal(t, u.startedCh("c"), "upstream start")
	if err := st.Send("x"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitSignal(t, entered, "pending check")
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	select {
	case err := <-ctxErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("check context error = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("pending check was not canceled")
	}
	waitSignal(t, u.cancelledCh("c"), "upstream cancellation")
	select {
	case code := <-results:
		if code == PermissionDenied {
			t.Fatalf("terminal code = %v, want a cancellation, not a denial", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("call did not complete")
	}
	if got := budget.QueuedBytes(); got != 0 {
		t.Fatalf("QueuedBytes = %d, want 0", got)
	}
}
