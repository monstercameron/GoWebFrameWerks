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
	"testing"
	"time"
)

// TestEarlyUpstreamReplyIsDelivered pins that a response which finishes before
// the client has sent its request is still delivered in order: every message,
// then the terminal status. The upstream here answers without reading the
// request, and the test waits until the terminal frame has arrived before it
// sends the request, so the interleaving is forced instead of left to timing.
func TestEarlyUpstreamReplyIsDelivered(t *testing.T) {
	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen err = %v", err)
	}
	srv := &http.Server{
		Protocols: &protos,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/grpc")
			w.Header().Add("Trailer", "Grpc-Status")
			w.WriteHeader(http.StatusOK)
			out, _ := EncodeLPM([]byte("partial"), false)
			_, _ = w.Write(out)
			if r.URL.Path == "/pkg.Early/OK" {
				w.Header().Set("Grpc-Status", "0")
			}
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	mux := http.NewServeMux()
	mux.Handle("/_fw/grpc-ws", NewUpstreamProxy("http://"+ln.Addr().String(), nil))
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/_fw/grpc-ws")
	if err != nil {
		t.Fatalf("Dial err = %v", err)
	}
	defer func() { _ = client.Close() }()

	tests := []struct {
		name     string
		method   string
		wantCode Code
		wantEOF  bool
	}{
		{name: "missing status", method: "/pkg.Early/Missing", wantCode: Internal},
		{name: "ok status", method: "/pkg.Early/OK", wantEOF: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cs, err := client.openStream(ctx, tc.method)
			if err != nil {
				t.Fatalf("openStream err = %v", err)
			}
			defer func() { _ = cs.closeLocal() }()
			for {
				cs.mu.Lock()
				done := cs.remoteDone
				cs.mu.Unlock()
				if done {
					break
				}
				select {
				case <-cs.notifyCh:
				case <-ctx.Done():
					t.Fatalf("stream did not finish: %v", ctx.Err())
				}
			}
			raw, _ := StringCodec{}.Marshal("x")
			if err := cs.sendRequest(raw); err != nil {
				t.Fatalf("sendRequest after early reply err = %v, want nil", err)
			}
			got, err := cs.recvRaw()
			if err != nil || string(got) != "partial" {
				t.Fatalf("first recv = (%q, %v), want partial", got, err)
			}
			_, err = cs.recvRaw()
			var st *Status
			switch {
			case tc.wantEOF && !errors.Is(err, io.EOF):
				t.Fatalf("second recv err = %v, want io.EOF", err)
			case !tc.wantEOF && (!errors.As(err, &st) || st.Code != tc.wantCode):
				t.Fatalf("second recv err = %v, want code %v", err, tc.wantCode)
			}
		})
	}
}
