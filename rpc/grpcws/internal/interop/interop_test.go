// Package interop checks the grpcws tunnel against an independent gRPC
// implementation (google.golang.org/grpc). It lives in its own module so the
// framework's root go.mod stays standard-library only.
//
// The framework has no native HTTP/2 gRPC server: grpcws.Server speaks the
// grpc-ws.v1 WebSocket tunnel and grpcws.UpstreamProxy bridges that tunnel to
// an HTTP/2 gRPC server. Every test therefore drives a grpcws.Method client
// through UpstreamProxy into a real grpc-go server; there is no grpc-go client
// against a framework-native HTTP/2 gRPC endpoint to test.
package interop

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/monstercameron/GoWebFrameWerks/rpc/grpcws"
)

// rawCodec replaces grpc-go's default "proto" codec so messages travel as the
// raw bytes the tunnel carries, with no generated protobuf code.
type rawCodec struct{}

func (rawCodec) Name() string { return "proto" }

func (rawCodec) Marshal(v any) ([]byte, error) {
	b, ok := v.([]byte)
	if !ok {
		return nil, errors.New("rawCodec: not bytes")
	}
	return append([]byte(nil), b...), nil
}

func (rawCodec) Unmarshal(b []byte, v any) error {
	p, ok := v.(*[]byte)
	if !ok {
		return errors.New("rawCodec: not *[]byte")
	}
	*p = append([]byte(nil), b...)
	return nil
}

func init() { encoding.RegisterCodec(rawCodec{}) }

const (
	pathUnary  = "/interop.Peer/Unary"
	pathServer = "/interop.Peer/Server"
	pathClient = "/interop.Peer/Client"
	pathBidi   = "/interop.Peer/Bidi"
)

// peer is the grpc-go service under test. started receives a value when a
// blocking handler is running; cancelled receives one each time a handler
// observes its context ending.
type peer struct {
	started   chan struct{}
	cancelled chan error
}

type peerService interface{}

func (p *peer) watch(ctx context.Context) {
	p.started <- struct{}{}
	<-ctx.Done()
	p.cancelled <- ctx.Err()
}

func (p *peer) unary(_ any, ctx context.Context, dec func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
	var in []byte
	if err := dec(&in); err != nil {
		return nil, err
	}
	md, _ := metadata.FromIncomingContext(ctx)
	_ = grpc.SetTrailer(ctx, metadata.Pairs("x-peer-trailer", "unary"))
	switch string(in) {
	case "fail":
		return nil, status.Error(codes.InvalidArgument, "bad input")
	case "slow":
		p.watch(ctx)
		return nil, status.FromContextError(ctx.Err()).Err()
	case "deadline":
		_, ok := ctx.Deadline()
		if ok {
			return []byte("deadline:yes"), nil
		}
		return []byte("deadline:no"), nil
	}
	out := append(append([]byte(nil), in...), '!')
	out = append(out, strings.Join(md.Get("x-echo"), ",")...)
	return out, nil
}

func (p *peer) serverStream(_ any, stream grpc.ServerStream) error {
	var in []byte
	if err := stream.RecvMsg(&in); err != nil {
		return err
	}
	stream.SetTrailer(metadata.Pairs("x-peer-trailer", "server"))
	switch string(in) {
	case "many":
		for _, m := range []string{"1", "2", "3"} {
			if err := stream.SendMsg([]byte(m)); err != nil {
				return err
			}
		}
		return nil
	case "fail":
		if err := stream.SendMsg([]byte("first")); err != nil {
			return err
		}
		return status.Error(codes.NotFound, "gone")
	case "block":
		if err := stream.SendMsg([]byte("first")); err != nil {
			return err
		}
		p.watch(stream.Context())
		return stream.Context().Err()
	}
	return stream.SendMsg(append(append([]byte(nil), in...), '!'))
}

func (p *peer) clientStream(_ any, stream grpc.ServerStream) error {
	var all []byte
	for {
		var in []byte
		err := stream.RecvMsg(&in)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if string(in) == "fail" {
			stream.SetTrailer(metadata.Pairs("x-peer-trailer", "client"))
			return status.Error(codes.FailedPrecondition, "client stream refused")
		}
		all = append(all, in...)
	}
	stream.SetTrailer(metadata.Pairs("x-peer-trailer", "client"))
	return stream.SendMsg(append(all, '!'))
}

func (p *peer) bidi(_ any, stream grpc.ServerStream) error {
	stream.SetTrailer(metadata.Pairs("x-peer-trailer", "bidi"))
	for {
		var in []byte
		err := stream.RecvMsg(&in)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch string(in) {
		case "fail":
			return status.Error(codes.PermissionDenied, "denied")
		case "block":
			p.watch(stream.Context())
			return stream.Context().Err()
		}
		if err := stream.SendMsg(append(append([]byte(nil), in...), '!')); err != nil {
			return err
		}
	}
}

// fixture starts the grpc-go peer, an UpstreamProxy in front of it, and a
// grpcws client dialled through the tunnel.
type fixture struct {
	peer   *peer
	client *grpcws.Client
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &peer{started: make(chan struct{}, 8), cancelled: make(chan error, 8)}
	server := grpc.NewServer()
	server.RegisterService(&grpc.ServiceDesc{
		ServiceName: "interop.Peer",
		HandlerType: (*peerService)(nil),
		Methods:     []grpc.MethodDesc{{MethodName: "Unary", Handler: p.unary}},
		Streams: []grpc.StreamDesc{
			{StreamName: "Server", Handler: p.serverStream, ServerStreams: true},
			{StreamName: "Client", Handler: p.clientStream, ClientStreams: true},
			{StreamName: "Bidi", Handler: p.bidi, ServerStreams: true, ClientStreams: true},
		},
	}, p)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	proxy := httptest.NewServer(grpcws.NewUpstreamProxy("http://"+listener.Addr().String(), nil, grpcws.WithAllowedOrigins("http://example.test")))
	t.Cleanup(proxy.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := grpcws.Dial(ctx, "ws"+strings.TrimPrefix(proxy.URL, "http")+"/", grpcws.WithOrigin("http://example.test"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return &fixture{peer: p, client: c}
}

func method(t *testing.T, path string, mode grpcws.MethodMode) grpcws.Method[[]byte, []byte] {
	t.Helper()
	m, err := grpcws.NewMethod(path, mode, grpcws.RawBytesCodec{}, grpcws.RawBytesCodec{})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func wantCode(t *testing.T, err error, code grpcws.Code, msg string) *grpcws.Status {
	t.Helper()
	var st *grpcws.Status
	if !errors.As(err, &st) {
		t.Fatalf("got error %v, want *grpcws.Status", err)
	}
	if st.Code != code || st.Message != msg {
		t.Fatalf("got status %v %q, want %v %q", st.Code, st.Message, code, msg)
	}
	return st
}

func wantTrailer(t *testing.T, md grpcws.Metadata, want string) {
	t.Helper()
	if got := md.Get("x-peer-trailer"); len(got) != 1 || got[0] != want {
		t.Fatalf("got trailer x-peer-trailer %v, want [%s]", got, want)
	}
}

func waitStarted(t *testing.T, f *fixture) {
	t.Helper()
	select {
	case <-f.peer.started:
	case <-testCtx(t).Done():
		t.Fatal("grpc-go handler never started")
	}
}

func waitCancelled(t *testing.T, f *fixture) {
	t.Helper()
	select {
	case <-f.peer.cancelled:
		select { // consume this handler's start signal so later waits see their own
		case <-f.peer.started:
		default:
		}
	case <-testCtx(t).Done():
		t.Fatal("grpc-go handler never observed cancellation")
	}
}

func TestUnary(t *testing.T) {
	f := newFixture(t)
	m := method(t, pathUnary, grpcws.UnaryMode)

	t.Run("echo with metadata", func(t *testing.T) {
		ctx := grpcws.WithOutgoingMetadata(testCtx(t), grpcws.Pairs("x-echo", "hello"))
		got, err := grpcws.UnaryMethod(ctx, f.client, m, []byte("a"))
		if err != nil || string(got) != "a!hello" {
			t.Fatalf("got %q, %v; want a!hello, nil", got, err)
		}
	})
	t.Run("status code message and trailers", func(t *testing.T) {
		_, err := grpcws.UnaryMethod(testCtx(t), f.client, m, []byte("fail"))
		st := wantCode(t, err, grpcws.InvalidArgument, "bad input")
		wantTrailer(t, st.Trailers, "unary")
	})
	t.Run("unknown method", func(t *testing.T) {
		missing := method(t, "/interop.Peer/Missing", grpcws.UnaryMode)
		_, err := grpcws.UnaryMethod(testCtx(t), f.client, missing, []byte("a"))
		var st *grpcws.Status
		if !errors.As(err, &st) || st.Code != grpcws.Unimplemented {
			t.Fatalf("got %v, want Unimplemented status", err)
		}
	})
	t.Run("deadline reaches the peer", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(testCtx(t), 5*time.Second)
		defer cancel()
		got, err := grpcws.UnaryMethod(ctx, f.client, m, []byte("deadline"))
		if err != nil || string(got) != "deadline:yes" {
			t.Fatalf("got %q, %v; want deadline:yes, nil", got, err)
		}
		got, err = grpcws.UnaryMethod(testCtx(t), f.client, m, []byte("deadline"))
		if err != nil {
			t.Fatal(err)
		}
		// testCtx also has a deadline; the tunnel forwards every context deadline.
		if string(got) != "deadline:yes" {
			t.Fatalf("got %q, want deadline:yes", got)
		}
	})
	t.Run("deadline exceeded", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(testCtx(t), 100*time.Millisecond)
		defer cancel()
		_, err := grpcws.UnaryMethod(ctx, f.client, m, []byte("slow"))
		var st *grpcws.Status
		if !errors.As(err, &st) || st.Code != grpcws.DeadlineExceeded {
			t.Fatalf("got %v, want DeadlineExceeded status", err)
		}
		waitCancelled(t, f)
	})
	t.Run("cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(testCtx(t))
		done := make(chan error, 1)
		go func() {
			_, err := grpcws.UnaryMethod(ctx, f.client, m, []byte("slow"))
			done <- err
		}()
		waitStarted(t, f)
		cancel()
		err := <-done
		var st *grpcws.Status
		if !errors.As(err, &st) || st.Code != grpcws.Canceled {
			t.Fatalf("got %v, want Canceled status", err)
		}
		waitCancelled(t, f)
	})
}

func TestServerStream(t *testing.T) {
	f := newFixture(t)
	m := method(t, pathServer, grpcws.ServerStreamMode)

	t.Run("messages then trailers", func(t *testing.T) {
		s, err := grpcws.OpenServerStreamMethod(testCtx(t), f.client, m, []byte("many"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		for _, want := range []string{"1", "2", "3"} {
			got, err := s.Recv()
			if err != nil || string(got) != want {
				t.Fatalf("got %q, %v; want %q, nil", got, err, want)
			}
		}
		if _, err := s.Recv(); !errors.Is(err, io.EOF) {
			t.Fatalf("got %v, want io.EOF", err)
		}
		wantTrailer(t, s.Trailer(), "server")
	})
	t.Run("status after a message", func(t *testing.T) {
		s, err := grpcws.OpenServerStreamMethod(testCtx(t), f.client, m, []byte("fail"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if got, err := s.Recv(); err != nil || string(got) != "first" {
			t.Fatalf("got %q, %v; want first, nil", got, err)
		}
		_, err = s.Recv()
		st := wantCode(t, err, grpcws.NotFound, "gone")
		wantTrailer(t, st.Trailers, "server")
	})
	t.Run("client cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(testCtx(t))
		s, err := grpcws.OpenServerStreamMethod(ctx, f.client, m, []byte("block"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if got, err := s.Recv(); err != nil || string(got) != "first" {
			t.Fatalf("got %q, %v; want first, nil", got, err)
		}
		cancel()
		waitCancelled(t, f)
		_, err = s.Recv()
		var st *grpcws.Status
		if !errors.As(err, &st) || st.Code != grpcws.Canceled {
			t.Fatalf("got %v, want Canceled status", err)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(testCtx(t), 150*time.Millisecond)
		defer cancel()
		s, err := grpcws.OpenServerStreamMethod(ctx, f.client, m, []byte("block"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if _, err := s.Recv(); err != nil {
			t.Fatal(err)
		}
		_, err = s.Recv()
		var st *grpcws.Status
		if !errors.As(err, &st) || st.Code != grpcws.DeadlineExceeded {
			t.Fatalf("got %v, want DeadlineExceeded status", err)
		}
		waitCancelled(t, f)
	})
}

func TestClientStream(t *testing.T) {
	f := newFixture(t)
	m := method(t, pathClient, grpcws.ClientStreamMode)

	t.Run("half close then reply and trailers", func(t *testing.T) {
		s, err := grpcws.OpenClientStreamMethod(testCtx(t), f.client, m)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		for _, msg := range []string{"a", "b", "c"} {
			if err := s.Send([]byte(msg)); err != nil {
				t.Fatal(err)
			}
		}
		got, err := s.CloseAndRecv()
		if err != nil || string(got) != "abc!" {
			t.Fatalf("got %q, %v; want abc!, nil", got, err)
		}
		wantTrailer(t, s.Trailer(), "client")
	})
	t.Run("status", func(t *testing.T) {
		s, err := grpcws.OpenClientStreamMethod(testCtx(t), f.client, m)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if err := s.Send([]byte("fail")); err != nil {
			t.Fatal(err)
		}
		_, err = s.CloseAndRecv()
		st := wantCode(t, err, grpcws.FailedPrecondition, "client stream refused")
		wantTrailer(t, st.Trailers, "client")
	})
}

func TestBidiStream(t *testing.T) {
	f := newFixture(t)
	m := method(t, pathBidi, grpcws.BidiStreamMode)

	t.Run("interleaved echo and half close", func(t *testing.T) {
		s, err := grpcws.OpenBidiStreamMethod(testCtx(t), f.client, m)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		for _, msg := range []string{"x", "y"} {
			if err := s.Send([]byte(msg)); err != nil {
				t.Fatal(err)
			}
			got, err := s.Recv()
			if err != nil || string(got) != msg+"!" {
				t.Fatalf("got %q, %v; want %q, nil", got, err, msg+"!")
			}
		}
		if err := s.CloseSend(); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Recv(); !errors.Is(err, io.EOF) {
			t.Fatalf("got %v, want io.EOF", err)
		}
		wantTrailer(t, s.Trailer(), "bidi")
	})
	t.Run("status", func(t *testing.T) {
		s, err := grpcws.OpenBidiStreamMethod(testCtx(t), f.client, m)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if err := s.Send([]byte("fail")); err != nil {
			t.Fatal(err)
		}
		_, err = s.Recv()
		st := wantCode(t, err, grpcws.PermissionDenied, "denied")
		wantTrailer(t, st.Trailers, "bidi")
	})
	t.Run("client cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(testCtx(t))
		s, err := grpcws.OpenBidiStreamMethod(ctx, f.client, m)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if err := s.Send([]byte("block")); err != nil {
			t.Fatal(err)
		}
		waitStarted(t, f)
		cancel()
		waitCancelled(t, f)
	})
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(testCtx(t), 150*time.Millisecond)
		defer cancel()
		s, err := grpcws.OpenBidiStreamMethod(ctx, f.client, m)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if err := s.Send([]byte("block")); err != nil {
			t.Fatal(err)
		}
		_, err = s.Recv()
		var st *grpcws.Status
		if !errors.As(err, &st) || st.Code != grpcws.DeadlineExceeded {
			t.Fatalf("got %v, want DeadlineExceeded status", err)
		}
		waitCancelled(t, f)
	})
}

// TestDescriptorRejectsWrongMode checks the shared descriptor refuses a call in
// a mode it was not bound to, before anything reaches the peer.
func TestDescriptorRejectsWrongMode(t *testing.T) {
	f := newFixture(t)
	m := method(t, pathUnary, grpcws.UnaryMode)
	if _, err := grpcws.OpenBidiStreamMethod(testCtx(t), f.client, m); err == nil {
		t.Fatal("got nil error opening a unary descriptor as bidi, want rejection")
	}
}
