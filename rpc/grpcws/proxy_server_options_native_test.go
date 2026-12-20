//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// dialCounter counts upstream requests per X-Session value.
type dialCounter struct {
	rt http.RoundTripper
	mu sync.Mutex
	n  map[string]int
}

func newDialCounter() *dialCounter {
	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	return &dialCounter{rt: &http.Transport{Protocols: &protos}, n: map[string]int{}}
}

func (d *dialCounter) RoundTrip(r *http.Request) (*http.Response, error) {
	d.mu.Lock()
	d.n[r.Header.Get("X-Session")]++
	d.mu.Unlock()
	return d.rt.RoundTrip(r)
}

func (d *dialCounter) count(sess string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.n[sess]
}

func routedHarness(t *testing.T, u *proxyUpstream, client *http.Client, opts ...ProxyOption) *Client {
	t.Helper()
	base := "http://" + u.addr
	opts = append([]ProxyOption{WithProxyRoutes(map[string]string{"/t.S/Echo": base}, true)}, opts...)
	proxy := NewRoutedUpstreamProxy("", client, opts...)
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", proxy)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	c, err := Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/_fw/grpc-ws")
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// TestRoutedProxyAdmissionAndDeliveryCheck proves on one routed instance that
// admission, strict routes and the delivery check compose.
func TestRoutedProxyAdmissionAndDeliveryCheck(t *testing.T) {
	u := newProxyUpstream(t, nil)
	dials := newDialCounter()
	var revoked sync.Map
	var completions atomic.Int32
	budget := NewQueueBudget(1 << 20)
	admit := func(_ context.Context, call ProxyCall) error {
		for _, s := range call.Metadata["x-session"] {
			if s == "deny" {
				return NewStatus(PermissionDenied, "denied")
			}
		}
		return nil
	}
	client := routedHarness(t, u, &http.Client{Transport: dials},
		WithProxyAdmission(admit, func(context.Context, ProxyCall, ProxyResult) { completions.Add(1) }),
		WithProxyServerOptions(WithQueueBudget(budget), WithDeliveryCheck(revokedCheck(&revoked), time.Second)))

	// A denied OPEN dials nothing.
	ctx := WithOutgoingMetadata(context.Background(), Pairs("x-session", "deny"))
	st, err := OpenBidiStream(ctx, client, "/t.S/Echo", Codec[string](StringCodec{}), Codec[string](StringCodec{}))
	if err == nil {
		_ = st.Send("x")
		_, err = st.Recv()
		_ = st.Close()
	}
	wantCode(t, err, PermissionDenied)

	// A method outside the strict routes is still rejected.
	st2, err := OpenBidiStream(context.Background(), client, "/t.S/Other", Codec[string](StringCodec{}), Codec[string](StringCodec{}))
	if err == nil {
		_, err = st2.Recv()
		_ = st2.Close()
	}
	wantCode(t, err, Unimplemented)

	a, b := openEcho(t, client, "a"), openEcho(t, client, "b")
	waitSignal(t, u.startedCh("a"), "upstream start a")
	waitSignal(t, u.startedCh("b"), "upstream start b")
	echoOnce(t, a, "warm")
	echoOnce(t, b, "warm")
	revoked.Store("a", true)
	for i := 0; i < 3; i++ {
		if err := a.Send("queued"); err != nil {
			wantCode(t, err, PermissionDenied)
			break
		}
	}
	_, err = a.Recv()
	wantCode(t, err, PermissionDenied)
	waitSignal(t, u.cancelledCh("a"), "upstream cancellation of a")
	finishClean(t, b)

	if got := dials.count("deny"); got != 0 {
		t.Fatalf("upstream dials for denied OPEN = %d, want 0", got)
	}
	if got := budget.QueuedBytes(); got != 0 {
		t.Fatalf("QueuedBytes = %d, want 0", got)
	}
	if errors.Is(err, io.EOF) {
		t.Fatalf("revoked stream ended with EOF, want PermissionDenied")
	}
}

// TestRoutedProxyBuildRetirement proves a retired build gets typed reload
// trailers from a routed proxy on an existing socket and reaches no upstream.
func TestRoutedProxyBuildRetirement(t *testing.T) {
	u := newProxyUpstream(t, nil)
	dials := newDialCounter()
	proxy := NewRoutedUpstreamProxy("", &http.Client{Transport: dials},
		WithProxyRoutes(map[string]string{"/t.S/Echo": "http://" + u.addr}, true),
		WithProxyServerOptions(WithBuildPolicy(NewBuildPolicy("b2", "b1"))))
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", proxy)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	ctx, _ := hubContext(t)
	c, err := Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/_fw/grpc-ws", WithBuildVersion("b0"))
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	for i := 0; i < 2; i++ {
		_, err = Unary(ctx, c, "/t.S/Echo", "x", StringCodec{}, StringCodec{})
		var rr *ReloadRequiredError
		if !errors.As(err, &rr) || rr.ServerBuild != "b2" {
			t.Fatalf("call %d err = %v, want reload required for b2", i, err)
		}
	}
	if got := dials.count(""); got != 0 {
		t.Fatalf("upstream dials = %d, want 0", got)
	}
}

// TestRoutedProxySharedBudgetRelease checks that one app-wide budget returns to
// zero after streams end by cancellation and by disconnect on two routed sockets.
func TestRoutedProxySharedBudgetRelease(t *testing.T) {
	u := newProxyUpstream(t, nil)
	budget := NewQueueBudget(1 << 20)
	opt := WithProxyServerOptions(WithQueueBudget(budget), WithMaxSocketQueueBytes(1<<16))
	c1 := routedHarness(t, u, nil, opt)
	c2 := routedHarness(t, u, nil, opt)
	a, b := openEcho(t, c1, "s1"), openEcho(t, c2, "s2")
	waitSignal(t, u.startedCh("s1"), "start s1")
	waitSignal(t, u.startedCh("s2"), "start s2")
	echoOnce(t, a, "one")
	echoOnce(t, b, "two")
	if err := a.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitSignal(t, u.cancelledCh("s1"), "cancel s1")
	if err := c2.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitSignal(t, u.cancelledCh("s2"), "cancel s2")
	if got := budget.QueuedBytes(); got != 0 {
		t.Fatalf("QueuedBytes = %d, want 0", got)
	}
}
