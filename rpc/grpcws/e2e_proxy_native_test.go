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
	"sync/atomic"
	"testing"
	"time"
)

// e2eConn is a raw tunnel client that stashes frames for other streams while
// waiting for one.
type e2eConn struct {
	t       *testing.T
	conn    wsConn
	pending []Frame
}

func dialE2E(t *testing.T, wsURL string) *e2eConn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dialWS(ctx, wsURL, dialOptions{maxFrameBytes: DefaultMaxMessageBytes + 64*1024})
	if err != nil {
		t.Fatalf("dialWS: %v", err)
	}
	// The watchdog turns a lost frame into a failure instead of a hung run.
	watchdog := time.AfterFunc(20*time.Second, func() { _ = conn.Close() })
	t.Cleanup(func() {
		watchdog.Stop()
		_ = conn.Close()
	})
	return &e2eConn{t: t, conn: conn}
}

func (c *e2eConn) send(f Frame) {
	c.t.Helper()
	raw, err := EncodeFrame(f)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := c.conn.Send(raw); err != nil {
		c.t.Fatalf("Send: %v", err)
	}
}

func (c *e2eConn) open(id uint32, method string) {
	c.t.Helper()
	op, err := EncodeOpenPayload(OpenPayload{Method: method})
	if err != nil {
		c.t.Fatal(err)
	}
	c.send(Frame{StreamID: id, Type: FrameOpen, Payload: op})
}

func (c *e2eConn) data(id uint32, msg []byte) {
	c.t.Helper()
	lpm, err := EncodeLPM(msg, false)
	if err != nil {
		c.t.Fatal(err)
	}
	c.send(Frame{StreamID: id, Type: FrameData, Payload: lpm})
}

// next returns the next frame of stream id with the given type.
func (c *e2eConn) next(id uint32, typ FrameType) Frame {
	c.t.Helper()
	for i, f := range c.pending {
		if f.StreamID == id && f.Type == typ {
			c.pending = append(c.pending[:i], c.pending[i+1:]...)
			return f
		}
	}
	for {
		raw, err := c.conn.Recv()
		if err != nil {
			c.t.Fatalf("Recv while waiting for stream %d type %v: %v", id, typ, err)
		}
		f, err := DecodeFrame(raw, DefaultMaxMessageBytes+64*1024)
		if err != nil {
			c.t.Fatal(err)
		}
		if f.StreamID == id && f.Type == typ {
			return f
		}
		c.pending = append(c.pending, f)
	}
}

func (c *e2eConn) trailers(id uint32) TrailersPayload {
	c.t.Helper()
	tp, err := DecodeTrailersPayload(c.next(id, FrameTrailers).Payload)
	if err != nil {
		c.t.Fatal(err)
	}
	return tp
}

// startH2C serves handler over unencrypted HTTP/2 on loopback.
func startH2C(t *testing.T, handler http.Handler) string {
	t.Helper()
	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler, Protocols: &protos}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-done
	})
	return "http://" + ln.Addr().String()
}

// startTunnel serves h at the tunnel path and returns the ws URL plus a
// channel that is closed when the last ServeHTTP call has returned.
func startTunnel(t *testing.T, h http.Handler) (string, <-chan struct{}) {
	t.Helper()
	returned := make(chan struct{})
	var once sync.Once
	mux := http.NewServeMux()
	mux.HandleFunc("/_fw/grpc-ws", func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		once.Do(func() { close(returned) })
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws", returned
}

// grpcOK flushes gRPC response headers and returns a function that ends the
// call with Grpc-Status 0.
func grpcOK(w http.ResponseWriter) (finish func()) {
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Add("Trailer", "Grpc-Status")
	w.WriteHeader(http.StatusOK)
	w.(http.Flusher).Flush()
	return func() { w.Header().Set("Grpc-Status", "0") }
}

func TestRoutedProxyTwoMethodsOneSocketIndependentCancel(t *testing.T) {
	type backend struct {
		started  chan struct{}
		release  chan struct{}
		canceled chan struct{}
		calls    atomic.Int32
	}
	newBackend := func() (*backend, string) {
		b := &backend{started: make(chan struct{}), release: make(chan struct{}), canceled: make(chan struct{})}
		return b, startH2C(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b.calls.Add(1)
			finish := grpcOK(w)
			close(b.started)
			select {
			case <-b.release:
				finish()
			case <-r.Context().Done():
				close(b.canceled)
			}
		}))
	}
	left, leftURL := newBackend()
	right, rightURL := newBackend()
	var declined atomic.Int32
	declinedURL := startH2C(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { declined.Add(1) }))

	const leftM, rightM, thirdM = "/svc.Left/Call", "/svc.Right/Call", "/svc.Third/Call"
	type result struct {
		method string
		code   Code
	}
	completions := make(chan result, 8)
	var admitted atomic.Int32
	proxy := NewRoutedUpstreamProxy(declinedURL, nil,
		WithProxyRoutes(map[string]string{leftM: leftURL, rightM: rightURL}, true),
		WithProxyAdmission(func(context.Context, ProxyCall) error { admitted.Add(1); return nil },
			func(_ context.Context, call ProxyCall, r ProxyResult) {
				completions <- result{call.FullMethod, r.Code}
			}))
	wsURL, returned := startTunnel(t, proxy)
	c := dialE2E(t, wsURL)

	c.open(1, leftM)
	c.open(2, rightM)
	<-left.started
	<-right.started
	c.open(3, thirdM)
	if got := c.trailers(3).Code; got != Unimplemented {
		t.Errorf("got status %v for the declined method, want Unimplemented", got)
	}

	// Cancel the left call; the right call must still be live.
	c.send(Frame{StreamID: 1, Type: FrameReset, Payload: EncodeResetPayload(Canceled)})
	<-left.canceled
	select {
	case <-right.canceled:
		t.Fatal("right call was canceled with the left one")
	default:
	}
	close(right.release)
	if got := c.trailers(2).Code; got != OK {
		t.Errorf("got right status %v, want OK", got)
	}

	got := map[string][]Code{}
	for range 3 {
		r := <-completions
		got[r.method] = append(got[r.method], r.code)
	}
	if err := c.conn.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	<-returned
	close(completions)
	for r := range completions {
		got[r.method] = append(got[r.method], r.code)
	}
	for _, m := range []string{leftM, rightM, thirdM} {
		if len(got[m]) != 1 {
			t.Errorf("got %d completions for %s, want exactly 1", len(got[m]), m)
		}
	}
	if len(got) != 3 {
		t.Errorf("got completions for %d methods, want 3", len(got))
	}
	if c := got[leftM]; len(c) == 1 && c[0] == OK {
		t.Errorf("canceled left call completed with %v, want a non-OK code", c[0])
	}
	if c := got[rightM]; len(c) == 1 && c[0] != OK {
		t.Errorf("got right completion %v, want OK", c[0])
	}
	if c := got[thirdM]; len(c) == 1 && c[0] != Unimplemented {
		t.Errorf("got declined completion %v, want Unimplemented", c[0])
	}
	if got := declined.Load(); got != 0 {
		t.Errorf("got %d upstream calls for the declined method, want 0", got)
	}
	if l, r := left.calls.Load(), right.calls.Load(); l != 1 || r != 1 {
		t.Errorf("got upstream calls left=%d right=%d, want 1 and 1", l, r)
	}
	if got := admitted.Load(); got != 2 {
		t.Errorf("got %d admissions, want 2 (the declined method is rejected before admission)", got)
	}
}

const (
	budgetStall = "/test.Budget/Stall"
	budgetFast  = "/test.Budget/Fast"
)

// TestSharedQueueBudgetStalledStreamTypedServer runs a stalled and a fast
// client-streaming call on one socket against a typed Server.
func TestSharedQueueBudgetStalledStreamTypedServer(t *testing.T) {
	const (
		streamCap = 40 // one 16-byte message is 21 bytes with its LPM header
		appLimit  = 100
		fastMsgs  = 8
	)
	budget := NewQueueBudget(appLimit)
	srv := NewServer(WithMaxStreamQueueBytes(streamCap), WithQueueBudget(budget))
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseStall := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseStall)
	stallDone := make(chan struct{})
	RegisterClientStream(srv, budgetStall, RawBytesCodec{}, StringCodec{}, func(ctx context.Context, _ *ClientStreamReader[[]byte]) (string, error) {
		defer close(stallDone)
		// Never reads, so its queue stays occupied until the budget rejects it.
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "stalled", nil
	})
	got := make(chan struct{}, fastMsgs)
	RegisterClientStream(srv, budgetFast, RawBytesCodec{}, StringCodec{}, func(_ context.Context, r *ClientStreamReader[[]byte]) (string, error) {
		for {
			if _, err := r.Recv(); err != nil {
				if err == io.EOF {
					return "fast", nil
				}
				return "", err
			}
			got <- struct{}{}
		}
	})
	wsURL, returned := startTunnel(t, srv)
	c := dialE2E(t, wsURL)
	msg := make([]byte, 16)

	c.open(1, budgetStall)
	c.open(2, budgetFast)
	c.data(1, msg)
	c.data(1, msg) // 42 bytes exceed the 40-byte stream cap
	if tp := c.trailers(1); tp.Code != ResourceExhausted {
		t.Fatalf("got stalled stream status %v, want ResourceExhausted", tp.Code)
	}
	for range fastMsgs {
		c.data(2, msg)
		<-got
	}
	c.send(Frame{StreamID: 2, Type: FrameHalfClose})
	if tp := c.trailers(2); tp.Code != OK {
		t.Errorf("got fast stream status %v, want OK", tp.Code)
	}
	if got := budget.PeakQueuedBytes(); got > appLimit {
		t.Errorf("got peak %d, want <= %d", got, appLimit)
	}
	t.Logf("typed server: peak queued bytes %d (limit %d, per-stream cap %d)", budget.PeakQueuedBytes(), appLimit, streamCap)

	releaseStall()
	<-stallDone
	_ = c.conn.Close()
	<-returned
	if got := budget.QueuedBytes(); got != 0 {
		t.Errorf("got %d queued bytes after teardown, want 0", got)
	}
}

// TestSharedQueueBudgetStalledStreamUpstreamProxy does the same through an
// UpstreamProxy. The proxy drains into the HTTP/2 transport until upstream flow
// control closes, so the stalled stream is fed until it trips its cap.
func TestSharedQueueBudgetStalledStreamUpstreamProxy(t *testing.T) {
	const (
		streamCap = 128 << 10
		appLimit  = 512 << 10
		fastMsgs  = 8
		chunk     = 32 << 10
		maxChunks = 256 // 8 MiB, far above the HTTP/2 window plus the cap
	)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseStall := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseStall)
	upstream := startH2C(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		finish := grpcOK(w)
		if r.URL.Path == budgetStall {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			finish()
			return
		}
		// Fast: echo each LPM message back.
		var hdr [lpmHeaderSize]byte
		for {
			if _, err := io.ReadFull(r.Body, hdr[:]); err != nil {
				finish()
				return
			}
			body := make([]byte, uint32BE(hdr[1:5]))
			if _, err := io.ReadFull(r.Body, body); err != nil {
				return
			}
			out, _ := EncodeLPM(body, false)
			_, _ = w.Write(out)
			w.(http.Flusher).Flush()
		}
	}))
	budget := NewQueueBudget(appLimit)
	proxy := NewUpstreamProxy(upstream, nil, WithMaxStreamQueueBytes(streamCap), WithQueueBudget(budget))
	wsURL, returned := startTunnel(t, proxy)
	c := dialE2E(t, wsURL)

	c.open(1, budgetStall)
	c.open(2, budgetFast)
	big := make([]byte, chunk)
	sent := 0
	for ; sent < maxChunks; sent++ {
		c.data(1, big)
	}
	if tp := c.trailers(1); tp.Code != ResourceExhausted {
		t.Fatalf("got stalled stream status %v, want ResourceExhausted", tp.Code)
	}
	msg := make([]byte, 16)
	for range fastMsgs {
		c.data(2, msg)
		if f := c.next(2, FrameData); len(f.Payload) != lpmHeaderSize+len(msg) {
			t.Fatalf("got echo of %d bytes, want %d", len(f.Payload), lpmHeaderSize+len(msg))
		}
	}
	c.send(Frame{StreamID: 2, Type: FrameHalfClose})
	if tp := c.trailers(2); tp.Code != OK {
		t.Errorf("got fast stream status %v, want OK", tp.Code)
	}
	if got := budget.PeakQueuedBytes(); got > appLimit {
		t.Errorf("got peak %d, want <= %d", got, appLimit)
	}
	t.Logf("upstream proxy: peak queued bytes %d (limit %d, per-stream cap %d)", budget.PeakQueuedBytes(), appLimit, streamCap)

	releaseStall()
	_ = c.conn.Close()
	<-returned
	if got := budget.QueuedBytes(); got != 0 {
		t.Errorf("got %d queued bytes after teardown, want 0", got)
	}
}
