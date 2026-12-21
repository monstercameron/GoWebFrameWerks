//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// drainRig is a live handler (typed server or upstream proxy) behind an
// httptest WebSocket endpoint, with methods the tests can hold open:
//
//	/t.S/Echo  unary, returns at once
//	/t.S/Hold  unary, returns after release is closed or fails when cancelled
//	/t.S/Block server stream, returns only when cancelled
type drainRig struct {
	wsURL     string
	drainer   Drainer
	draining  func() bool
	started   chan struct{} // one value per Hold/Block call that started
	cancelled chan struct{} // one value per Hold/Block call that was cancelled
	release   chan struct{}
	inflight  atomic.Int32
	stop      func()
	dial      func(*testing.T) *Client
	dialAgain func(context.Context) error
}

func (r *drainRig) enter() {
	r.inflight.Add(1)
	r.started <- struct{}{}
}

func (r *drainRig) leave(canceled bool) {
	r.inflight.Add(-1)
	if canceled {
		r.cancelled <- struct{}{}
	}
}

func newRig() *drainRig {
	return &drainRig{
		started:   make(chan struct{}, 16),
		cancelled: make(chan struct{}, 16),
		release:   make(chan struct{}),
	}
}

func newServerRig(t *testing.T) *drainRig {
	t.Helper()
	r := newRig()
	srv := NewServer()
	RegisterUnary(srv, "/t.S/Echo", StringCodec{}, StringCodec{}, func(ctx context.Context, req string) (string, error) {
		return "echo:" + req, nil
	})
	RegisterUnary(srv, "/t.S/Hold", StringCodec{}, StringCodec{}, func(ctx context.Context, req string) (string, error) {
		r.enter()
		select {
		case <-r.release:
			r.leave(false)
			return "held:" + req, nil
		case <-ctx.Done():
			r.leave(true)
			return "", ctx.Err()
		}
	})
	RegisterServerStream(srv, "/t.S/Block", StringCodec{}, StringCodec{}, func(ctx context.Context, req string, w *ServerStreamWriter[string]) error {
		r.enter()
		if err := w.Send("first"); err != nil {
			r.leave(false)
			return err
		}
		<-ctx.Done()
		r.leave(true)
		return ctx.Err()
	})
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", srv)
	ts := httptest.NewServer(mux)
	r.wsURL = "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws"
	r.drainer = srv
	r.draining = srv.drain.isDraining
	r.stop = ts.Close
	return r
}

func newExtendedServerRig(t *testing.T) *drainRig {
	t.Helper()
	r := newRig()
	srv := NewServer()
	registerDrainMethods(t, srv, r)
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", srv)
	ts := httptest.NewUnstartedServer(mux)
	ts.EnableHTTP2 = true
	enableExtendedConnect(t, ts.Config)
	ts.StartTLS()
	tlsConfig := ts.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	r.wsURL = "wss" + strings.TrimPrefix(ts.URL, "https") + "/_fw/grpc-ws"
	r.dial = func(t *testing.T) *Client {
		return dialExtendedTestClient(t, r.wsURL, tlsConfig, WithExtendedConnect(true))
	}
	r.dialAgain = func(ctx context.Context) error {
		_, err := dialWS(ctx, r.wsURL, dialOptions{extendedConnect: true, tlsClientConfig: tlsConfig, maxFrameBytes: DefaultMaxMessageBytes + 64*1024})
		return err
	}
	r.drainer = srv
	r.draining = srv.drain.isDraining
	r.stop = ts.Close
	return r
}

func registerDrainMethods(t *testing.T, srv *Server, r *drainRig) {
	t.Helper()
	RegisterUnary(srv, "/t.S/Echo", StringCodec{}, StringCodec{}, func(ctx context.Context, req string) (string, error) {
		return "echo:" + req, nil
	})
	RegisterUnary(srv, "/t.S/Hold", StringCodec{}, StringCodec{}, func(ctx context.Context, req string) (string, error) {
		r.enter()
		select {
		case <-r.release:
			r.leave(false)
			return "held:" + req, nil
		case <-ctx.Done():
			r.leave(true)
			return "", ctx.Err()
		}
	})
	RegisterServerStream(srv, "/t.S/Block", StringCodec{}, StringCodec{}, func(ctx context.Context, req string, w *ServerStreamWriter[string]) error {
		r.enter()
		if err := w.Send("first"); err != nil {
			r.leave(false)
			return err
		}
		<-ctx.Done()
		r.leave(true)
		return ctx.Err()
	})
}

func newProxyRig(t *testing.T) *drainRig {
	return newProxyRigMode(t, false)
}

func newProxyRigMode(t *testing.T, extended bool) *drainRig {
	t.Helper()
	r := newRig()
	up := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Add("Trailer", "Grpc-Status")
		switch req.URL.Path {
		case "/t.S/Echo", "/t.S/Hold":
			body, _ := io.ReadAll(req.Body)
			msg, _, _, _ := DecodeLPM(body, DefaultMaxMessageBytes)
			if req.URL.Path == "/t.S/Hold" {
				r.enter()
				select {
				case <-r.release:
					r.leave(false)
				case <-req.Context().Done():
					r.leave(true)
					return
				}
			}
			out, _ := EncodeLPM(append([]byte("echo:"), msg...), false)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(out)
			w.Header().Set("Grpc-Status", "0")
		case "/t.S/Block":
			io.Copy(io.Discard, req.Body)
			r.enter()
			out, _ := EncodeLPM([]byte("first"), false)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(out)
			w.(http.Flusher).Flush()
			<-req.Context().Done()
			r.leave(true)
		}
	})
	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen err = %v", err)
	}
	h2 := &http.Server{Handler: up, Protocols: &protos}
	served := make(chan struct{})
	go func() { defer close(served); _ = h2.Serve(ln) }()

	var cp http.Protocols
	cp.SetUnencryptedHTTP2(true)
	client := &http.Client{Transport: &http.Transport{Protocols: &cp}}
	proxy := NewDrainableUpstreamProxy("http://"+ln.Addr().String(), client)
	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", proxy)
	var stopFront func()
	if extended {
		ts := httptest.NewUnstartedServer(mux)
		ts.EnableHTTP2 = true
		enableExtendedConnect(t, ts.Config)
		ts.StartTLS()
		tlsConfig := ts.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		r.wsURL = "wss" + strings.TrimPrefix(ts.URL, "https") + "/_fw/grpc-ws"
		r.dial = func(t *testing.T) *Client {
			return dialExtendedTestClient(t, r.wsURL, tlsConfig, WithExtendedConnect(true))
		}
		r.dialAgain = func(ctx context.Context) error {
			_, err := dialWS(ctx, r.wsURL, dialOptions{extendedConnect: true, tlsClientConfig: tlsConfig, maxFrameBytes: DefaultMaxMessageBytes + 64*1024})
			return err
		}
		stopFront = ts.Close
	} else {
		ts := httptest.NewServer(mux)
		r.wsURL = "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws"
		stopFront = ts.Close
	}
	r.drainer = proxy
	r.draining = proxy.drain.isDraining
	r.stop = func() {
		stopFront()
		_ = h2.Close()
		<-served
		client.CloseIdleConnections()
	}
	return r
}

func newExtendedProxyRig(t *testing.T) *drainRig {
	return newProxyRigMode(t, true)
}

// waitUntil spins on cond without sleeping; it fails the test at the deadline.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		runtime.Gosched()
	}
}

// goroutineBaseline is taken before a rig starts; assertSettled compares after
// everything is closed, ignoring idle-connection goroutines that wind down
// asynchronously by waiting for the count to return.
func assertSettled(t *testing.T, base int) {
	t.Helper()
	http.DefaultClient.CloseIdleConnections()
	deadline := time.Now().Add(10 * time.Second)
	for runtime.NumGoroutine() > base {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			buf = buf[:runtime.Stack(buf, true)]
			t.Fatalf("goroutines = %d, want <= %d\n%s", runtime.NumGoroutine(), base, buf)
		}
		runtime.Gosched()
	}
}

func recv(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func drainAsync(ctx context.Context, d Drainer) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- d.Drain(ctx) }()
	return ch
}

func recvErr(t *testing.T, ch <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		return nil
	}
}

func TestDrain(t *testing.T) {
	kinds := []struct {
		name string
		new  func(*testing.T) *drainRig
	}{
		{"server HTTP/1.1 Upgrade", newServerRig},
		{"server HTTP/2 Extended CONNECT", newExtendedServerRig},
		{"proxy HTTP/1.1 Upgrade", newProxyRig},
		{"proxy HTTP/2 Extended CONNECT", newExtendedProxyRig},
	}
	scenarios := []struct {
		name string
		run  func(t *testing.T, r *drainRig)
	}{
		{"idle socket closes at once", drainIdle},
		{"completed unary then drain", drainAfterUnary},
		{"live stream cancelled at deadline", drainForcedTimeout},
		{"active call finishes within grace", drainGraceful},
		{"open after drain started is refused", drainLateOpen},
		{"repeated and concurrent drain", drainRepeated},
	}
	for _, k := range kinds {
		for _, sc := range scenarios {
			t.Run(k.name+"/"+sc.name, func(t *testing.T) {
				base := runtime.NumGoroutine()
				r := k.new(t)
				sc.run(t, r)
				r.stop()
				assertSettled(t, base)
			})
		}
	}
}

func dialRig(t *testing.T, r *drainRig) *Client {
	t.Helper()
	if r.dial != nil {
		return r.dial(t)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx, r.wsURL)
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	return c
}

func mustUnavailable(t *testing.T, err error) {
	t.Helper()
	var st *Status
	if !errors.As(err, &st) || st.Code != Unavailable {
		t.Fatalf("err = %v, want Unavailable status", err)
	}
}

func drainIdle(t *testing.T, r *drainRig) {
	c := dialRig(t, r)
	defer func() { _ = c.Close() }()
	if err := recvErr(t, drainAsync(context.Background(), r.drainer), "drain of idle socket"); err != nil {
		t.Fatalf("Drain err = %v, want nil", err)
	}
	// The server closed the idle socket, so a call on it fails.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := Unary(ctx, c, "/t.S/Echo", "x", StringCodec{}, StringCodec{}); err == nil {
		t.Fatal("Unary on drained connection succeeded, want error")
	}
	// New upgrades are refused with 503.
	var err error
	if r.dialAgain != nil {
		err = r.dialAgain(ctx)
	} else {
		_, err = Dial(ctx, r.wsURL)
	}
	if err == nil {
		t.Fatal("Dial after drain succeeded, want error")
	}
}

func drainAfterUnary(t *testing.T, r *drainRig) {
	c := dialRig(t, r)
	defer func() { _ = c.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := Unary(ctx, c, "/t.S/Echo", "hi", StringCodec{}, StringCodec{})
	if err != nil || got != "echo:hi" {
		t.Fatalf("Unary = (%q, %v), want echo:hi", got, err)
	}
	if err := recvErr(t, drainAsync(context.Background(), r.drainer), "drain after unary"); err != nil {
		t.Fatalf("Drain err = %v, want nil", err)
	}
}

func drainForcedTimeout(t *testing.T, r *drainRig) {
	c := dialRig(t, r)
	defer func() { _ = c.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stream, err := OpenServerStream(ctx, c, "/t.S/Block", "go", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("OpenServerStream err = %v", err)
	}
	defer func() { _ = stream.Close() }()
	recv(t, r.started, "stream start")
	if msg, err := stream.Recv(); err != nil || msg != "first" {
		t.Fatalf("Recv = (%q, %v), want first", msg, err)
	}

	dctx, dcancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer dcancel()
	err = r.drainer.Drain(dctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Drain err = %v, want DeadlineExceeded", err)
	}
	// The handler saw the cancellation (for the proxy the upstream server sees
	// it through the cancelled HTTP/2 stream) and has returned.
	recv(t, r.cancelled, "handler cancellation")
	if n := r.inflight.Load(); n != 0 {
		t.Fatalf("handlers in flight after Drain = %d, want 0", n)
	}
	if _, err := stream.Recv(); err == nil {
		t.Fatal("stream Recv after forced drain succeeded, want error")
	}
}

func drainGraceful(t *testing.T, r *drainRig) {
	c := dialRig(t, r)
	defer func() { _ = c.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	type result struct {
		msg string
		err error
	}
	res := make(chan result, 1)
	go func() {
		msg, err := Unary(ctx, c, "/t.S/Hold", "job", StringCodec{}, StringCodec{})
		res <- result{msg, err}
	}()
	recv(t, r.started, "held call start")

	done := drainAsync(context.Background(), r.drainer)
	waitUntil(t, "draining flag", r.draining)
	// A roundtrip on the same connection proves Drain is already in effect
	// while the held call is still active.
	_, err := Unary(ctx, c, "/t.S/Echo", "late", StringCodec{}, StringCodec{})
	mustUnavailable(t, err)
	select {
	case err := <-done:
		t.Fatalf("Drain returned %v while a call was active", err)
	default:
	}

	close(r.release)
	got := <-res
	if got.err != nil || got.msg != "echo:job" && got.msg != "held:job" {
		t.Fatalf("held Unary = (%q, %v), want success", got.msg, got.err)
	}
	if err := recvErr(t, done, "drain after call finished"); err != nil {
		t.Fatalf("Drain err = %v, want nil", err)
	}
	if n := r.inflight.Load(); n != 0 {
		t.Fatalf("handlers in flight = %d, want 0", n)
	}
}

func drainLateOpen(t *testing.T, r *drainRig) {
	c := dialRig(t, r)
	defer func() { _ = c.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stream, err := OpenServerStream(ctx, c, "/t.S/Block", "go", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("OpenServerStream err = %v", err)
	}
	defer func() { _ = stream.Close() }()
	recv(t, r.started, "stream start")

	dctx, dcancel := context.WithCancel(context.Background())
	done := drainAsync(dctx, r.drainer)
	waitUntil(t, "draining flag", r.draining)

	// OPEN frames of every shape are refused on the live connection.
	_, err = Unary(ctx, c, "/t.S/Echo", "late", StringCodec{}, StringCodec{})
	mustUnavailable(t, err)
	late, err := OpenServerStream(ctx, c, "/t.S/Block", "late", StringCodec{}, StringCodec{})
	if err == nil {
		_, err = late.Recv()
		_ = late.Close()
	}
	mustUnavailable(t, err)
	select {
	case <-r.started:
		t.Fatal("a late OPEN reached a handler")
	default:
	}

	dcancel()
	if err := recvErr(t, done, "forced drain"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Drain err = %v, want Canceled", err)
	}
}

func drainRepeated(t *testing.T, r *drainRig) {
	c := dialRig(t, r)
	defer func() { _ = c.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stream, err := OpenServerStream(ctx, c, "/t.S/Block", "go", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatalf("OpenServerStream err = %v", err)
	}
	defer func() { _ = stream.Close() }()
	recv(t, r.started, "stream start")

	dctx, dcancel := context.WithCancel(context.Background())
	first := drainAsync(dctx, r.drainer)
	second := drainAsync(context.Background(), r.drainer)
	waitUntil(t, "draining flag", r.draining)
	dcancel()
	if err := recvErr(t, first, "first drain"); !errors.Is(err, context.Canceled) {
		t.Fatalf("first Drain err = %v, want Canceled", err)
	}
	// The second drain has no deadline of its own and returns once the first
	// forced everything closed and joined.
	if err := recvErr(t, second, "second drain"); err != nil {
		t.Fatalf("second Drain err = %v, want nil", err)
	}
	if err := r.drainer.Drain(context.Background()); err != nil {
		t.Fatalf("Drain after drain err = %v, want nil", err)
	}
}

func TestDrainNilAndZeroValue(t *testing.T) {
	var s *Server
	if err := s.Drain(context.Background()); err != nil {
		t.Fatalf("nil Server Drain err = %v, want nil", err)
	}
	var p *UpstreamProxy
	if err := p.Drain(context.Background()); err != nil {
		t.Fatalf("nil UpstreamProxy Drain err = %v, want nil", err)
	}
	var _ Drainer = (*Server)(nil)
	var _ Drainer = (*UpstreamProxy)(nil)
	if err := NewServer().Drain(context.Background()); err != nil {
		t.Fatalf("Drain of unused Server err = %v, want nil", err)
	}
}

func TestReconnectToSecondInstanceResumesAfterApplicationCursor(t *testing.T) {
	newInstance := func(t *testing.T, waitForDrain bool) (string, *Server, func()) {
		t.Helper()
		srv := NewServer()
		RegisterServerStream(srv, "/feed.v1.Feed/Watch", StringCodec{}, StringCodec{}, func(ctx context.Context, after string, w *ServerStreamWriter[string]) error {
			last := 0
			if after != "" {
				if _, err := fmt.Sscanf(after, "%d", &last); err != nil {
					return err
				}
			}
			if waitForDrain {
				if err := w.Send("1"); err != nil {
					return err
				}
				<-ctx.Done()
				return ctx.Err()
			}
			for seq := last + 1; seq <= 3; seq++ {
				if err := w.Send(strconv.Itoa(seq)); err != nil {
					return err
				}
			}
			return nil
		})
		mux := http.NewServeMux()
		mux.Handle("/_fw/grpc-ws", srv)
		ts := httptest.NewServer(mux)
		return "ws" + strings.TrimPrefix(ts.URL, "http") + "/_fw/grpc-ws", srv, ts.Close
	}
	urlA, a, closeA := newInstance(t, true)
	defer closeA()
	urlB, _, closeB := newInstance(t, false)
	defer closeB()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	clientA, err := Dial(ctx, urlA)
	if err != nil {
		t.Fatal(err)
	}
	defer clientA.Close()
	streamA, err := OpenServerStream(ctx, clientA, "/feed.v1.Feed/Watch", "", StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatal(err)
	}
	last, err := streamA.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if last != "1" {
		t.Fatalf("first sequence = %q, want %q", last, "1")
	}

	drainCtx, drainCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	err = a.Drain(drainCtx)
	drainCancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Drain err = %v, want DeadlineExceeded", err)
	}
	if _, err := streamA.Recv(); err == nil {
		t.Fatal("Recv after drain succeeded, want connection failure")
	}
	_ = streamA.Close()

	clientB, err := Dial(ctx, urlB)
	if err != nil {
		t.Fatal(err)
	}
	defer clientB.Close()
	streamB, err := OpenServerStream(ctx, clientB, "/feed.v1.Feed/Watch", last, StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatal(err)
	}
	defer streamB.Close()
	want := []string{"2", "3"}
	for _, seq := range want {
		got, err := streamB.Recv()
		if err != nil {
			t.Fatalf("Recv err = %v, want sequence %s", err, seq)
		}
		if got != seq {
			t.Fatalf("sequence = %q, want %q", got, seq)
		}
	}
	if _, err := streamB.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("final Recv err = %v, want EOF", err)
	}
}
