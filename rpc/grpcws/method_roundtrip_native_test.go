//go:build !js || !wasm

package grpcws

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/peerctx"
)

func newTestMethod(t *testing.T, name string, mode MethodMode) Method[string, string] {
	t.Helper()
	m, err := NewMethod("/test.Methods/"+name, mode, StringCodec{}, StringCodec{})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func dialTestServer(t *testing.T, srv *Server) *Client {
	t.Helper()
	wsURL, _ := startTunnel(t, srv)
	c, err := Dial(t.Context(), wsURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestMethodModeReportsDescriptorMode(t *testing.T) {
	for _, mode := range []MethodMode{UnaryMode, ServerStreamMode, ClientStreamMode, BidiStreamMode} {
		m := newTestMethod(t, "Mode", mode)
		if got := m.Mode(); got != mode {
			t.Errorf("Mode() = %v, want %v", got, mode)
		}
	}
}

// TestTypedMethodRoundTrips registers each streaming shape through its typed
// descriptor and calls it over a real socket with the matching Open*Method.
func TestTypedMethodRoundTrips(t *testing.T) {
	srv := NewServer()
	serverMethod := newTestMethod(t, "Server", ServerStreamMode)
	clientMethod := newTestMethod(t, "Client", ClientStreamMode)
	bidiMethod := newTestMethod(t, "Bidi", BidiStreamMode)
	RegisterServerStreamMethod(srv, serverMethod, func(_ context.Context, req string, w *ServerStreamWriter[string]) error {
		for _, suffix := range []string{"1", "2", "3"} {
			if err := w.Send(req + suffix); err != nil {
				return err
			}
		}
		return nil
	})
	RegisterClientStreamMethod(srv, clientMethod, func(_ context.Context, r *ClientStreamReader[string]) (string, error) {
		var got []string
		for {
			msg, err := r.Recv()
			if errors.Is(err, io.EOF) {
				return strings.Join(got, ","), nil
			}
			if err != nil {
				return "", err
			}
			got = append(got, msg)
		}
	})
	RegisterBidiStreamMethod(srv, bidiMethod, func(_ context.Context, s *BidiServerStream[string, string]) error {
		for {
			msg, err := s.Recv()
			if errors.Is(err, io.EOF) {
				return NewStatus(NotFound, "bidi done")
			}
			if err != nil {
				return err
			}
			if err := s.Send("re:" + msg); err != nil {
				return err
			}
		}
	})
	c := dialTestServer(t, srv)

	t.Run("server stream", func(t *testing.T) {
		st, err := OpenServerStreamMethod(t.Context(), c, serverMethod, "m")
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		var got []string
		for {
			msg, err := st.Recv()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("Recv: %v", err)
			}
			got = append(got, msg)
		}
		if want := "m1,m2,m3"; strings.Join(got, ",") != want {
			t.Errorf("got %v, want %s", got, want)
		}
	})

	t.Run("client stream", func(t *testing.T) {
		st, err := OpenClientStreamMethod(t.Context(), c, clientMethod)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		for _, msg := range []string{"a", "b", "c"} {
			if err := st.Send(msg); err != nil {
				t.Fatal(err)
			}
		}
		got, err := st.CloseAndRecv()
		if err != nil || got != "a,b,c" {
			t.Errorf("CloseAndRecv = (%q, %v), want (a,b,c, nil)", got, err)
		}
	})

	t.Run("bidi stream carries messages and the final status", func(t *testing.T) {
		st, err := OpenBidiStreamMethod(t.Context(), c, bidiMethod)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		for _, msg := range []string{"x", "y"} {
			if err := st.Send(msg); err != nil {
				t.Fatal(err)
			}
			if got, err := st.Recv(); err != nil || got != "re:"+msg {
				t.Fatalf("Recv = (%q, %v), want re:%s", got, err, msg)
			}
		}
		if err := st.CloseSend(); err != nil {
			t.Fatal(err)
		}
		_, err = st.Recv()
		status, ok := FromError(err)
		if !ok || status.Code != NotFound || status.Message != "bidi done" {
			t.Errorf("final Recv error = %v, want NotFound \"bidi done\"", err)
		}
	})
}

// TestOpenMethodRejectsWrongMode checks that a descriptor of one mode cannot
// open another, before anything is sent.
func TestOpenMethodRejectsWrongMode(t *testing.T) {
	c := dialTestServer(t, NewServer())
	unary := newTestMethod(t, "Unary", UnaryMode)
	if _, err := OpenServerStreamMethod(t.Context(), c, unary, "x"); err == nil {
		t.Error("OpenServerStreamMethod accepted a unary descriptor")
	}
	if _, err := OpenClientStreamMethod(t.Context(), c, unary); err == nil {
		t.Error("OpenClientStreamMethod accepted a unary descriptor")
	}
	if _, err := OpenBidiStreamMethod(t.Context(), c, unary); err == nil {
		t.Error("OpenBidiStreamMethod accepted a unary descriptor")
	}
}

func TestRegisterStreamMethodsPanicOnWrongMode(t *testing.T) {
	unary := newTestMethod(t, "Unary", UnaryMode)
	tests := []struct {
		name string
		reg  func(*Server)
	}{
		{"server stream", func(s *Server) {
			RegisterServerStreamMethod(s, unary, func(context.Context, string, *ServerStreamWriter[string]) error { return nil })
		}},
		{"client stream", func(s *Server) {
			RegisterClientStreamMethod(s, unary, func(context.Context, *ClientStreamReader[string]) (string, error) { return "", nil })
		}},
		{"bidi stream", func(s *Server) {
			RegisterBidiStreamMethod(s, unary, func(context.Context, *BidiServerStream[string, string]) error { return nil })
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("registering a unary descriptor did not panic")
				}
			}()
			tc.reg(NewServer())
		})
	}
}

// TestClientStreamCloseAndRecvOnCanceledContext covers the half-close of a
// stream whose context ended: the call reports Canceled and the stream is
// released.
func TestClientStreamCloseAndRecvOnCanceledContext(t *testing.T) {
	srv := NewServer()
	clientMethod := newTestMethod(t, "Client", ClientStreamMode)
	RegisterClientStreamMethod(srv, clientMethod, func(context.Context, *ClientStreamReader[string]) (string, error) { return "ok", nil })
	c := dialTestServer(t, srv)
	ctx, cancel := context.WithCancel(t.Context())
	st, err := OpenClientStreamMethod(ctx, c, clientMethod)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	_, err = st.CloseAndRecv()
	if status, ok := FromError(err); !ok || status.Code != Canceled {
		t.Errorf("CloseAndRecv error = %v, want Canceled", err)
	}
}

func TestQueueBudgetRejectionsAndSocketLimit(t *testing.T) {
	b := NewQueueBudget(10)
	if !b.reserve(6) || b.reserve(5) {
		t.Fatal("reserve(6) then reserve(5) over a limit of 10: want true then false")
	}
	if got := b.Rejections(); got != 1 {
		t.Errorf("Rejections() = %d, want 1", got)
	}
	b.release(6)
	if !b.reserve(10) {
		t.Fatal("reserve(10) after release failed")
	}
	if got := b.Rejections(); got != 1 {
		t.Errorf("Rejections() after a success = %d, want still 1", got)
	}
	tests := []struct {
		name string
		b    *QueueBudget
		want int
	}{
		{"limit", NewQueueBudget(10), 10},
		{"negative limit is unlimited", NewQueueBudget(-3), 0},
		{"nil budget", nil, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.b.optionSocketLimit(); got != tc.want {
				t.Errorf("optionSocketLimit() = %d, want %d", got, tc.want)
			}
		})
	}
	var nilBudget *QueueBudget
	if got := nilBudget.Rejections(); got != 0 {
		t.Errorf("nil Rejections() = %d, want 0", got)
	}
}

func TestReloadRequiredErrorMessage(t *testing.T) {
	status := NewStatus(FailedPrecondition, "retired")
	tests := []struct {
		name string
		err  *ReloadRequiredError
		want string
	}{
		{"nil", nil, "grpcws: reload required"},
		{"no server build", &ReloadRequiredError{Status: status}, "grpcws: client build is retired; reload required"},
		{"with server build", &ReloadRequiredError{ServerBuild: "b2", Status: status}, "grpcws: client build is retired; reload required (server build b2)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
	var target *Status
	if err := error(&ReloadRequiredError{Status: status}); !errors.As(err, &target) || target != status {
		t.Errorf("errors.As to *Status = %v, want the wrapped status", target)
	}
}

// TestSanitizedStatusMessageHidesDetail pins the fixed text a client sees for
// a server error, which must never include the handler's own message.
func TestSanitizedStatusMessageHidesDetail(t *testing.T) {
	tests := []struct {
		code Code
		want string
	}{
		{Canceled, "request canceled"},
		{DeadlineExceeded, "deadline exceeded"},
		{InvalidArgument, "invalid argument"},
		{ResourceExhausted, "resource exhausted"},
		{PermissionDenied, "permission denied"},
		{Unimplemented, "unimplemented"},
		{Unavailable, "upstream unavailable"},
		{Internal, "internal server error"},
		{Unknown, "internal server error"},
		{DataLoss, "internal server error"},
	}
	for _, tc := range tests {
		if got := sanitizedStatusMessage(tc.code); got != tc.want {
			t.Errorf("sanitizedStatusMessage(%v) = %q, want %q", tc.code, got, tc.want)
		}
	}
}

// TestServerHidesUnstructuredHandlerError checks the sanitizing end to end: a
// plain error's text goes to the error logger, the client sees only the fixed
// message.
func TestServerHidesUnstructuredHandlerError(t *testing.T) {
	logged := make(chan error, 1)
	srv := NewServer(WithErrorLogger(func(_ string, err error) { logged <- err }))
	m := newTestMethod(t, "Boom", UnaryMode)
	RegisterUnaryMethod(srv, m, func(context.Context, string) (string, error) {
		return "", errors.New("db password is hunter2")
	})
	c := dialTestServer(t, srv)
	_, err := UnaryMethod(t.Context(), c, m, "x")
	status, ok := FromError(err)
	if !ok || status.Code != Internal || status.Message != "internal server error" {
		t.Fatalf("got %v, want Internal \"internal server error\"", err)
	}
	if got := <-logged; got == nil || !strings.Contains(got.Error(), "hunter2") {
		t.Errorf("logger got %v, want the original error", got)
	}
}

// TestServerWithResolvedPeerHTTP1 drives WithResolvedPeer through NewServer
// over a real HTTP/1.1 connection: with the option the Origin is compared with
// the validated external host, without it with the request's own host.
func TestServerWithResolvedPeerHTTP1(t *testing.T) {
	peer := peerctx.Peer{Host: "app.example.com", Scheme: "https"}
	tests := []struct {
		name     string
		resolved bool
		origin   string // "" means the test server's own origin
		want     int
	}{
		{"on, external origin", true, "https://app.example.com", http.StatusSwitchingProtocols},
		{"on, request host origin", true, "", http.StatusForbidden},
		{"on, external host with the wrong scheme", true, "http://app.example.com", http.StatusForbidden},
		{"off, external origin", false, "https://app.example.com", http.StatusForbidden},
		{"off, request host origin", false, "", http.StatusSwitchingProtocols},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var opts []ServerOption
			if tc.resolved {
				opts = append(opts, WithResolvedPeer())
			}
			srv := NewServer(opts...)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				srv.ServeHTTP(w, r.WithContext(peerctx.With(r.Context(), peer)))
			}))
			t.Cleanup(ts.Close)
			origin := tc.origin
			if origin == "" {
				origin = ts.URL
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Sec-WebSocket-Version", "13")
			req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			req.Header.Set("Origin", origin)
			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.want)
			}
		})
	}
}
