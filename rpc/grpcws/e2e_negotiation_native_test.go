//go:build !js || !wasm

package grpcws

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// TestSubprotocolServerSelection pins the server side of the grpc-ws.v1
// negotiation rules in docs/grpc-ws-v1.md.
func TestSubprotocolServerSelection(t *testing.T) {
	ts, _ := startTestServer(t, NewServer())
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		offer      string
		wantStatus int
		wantSelect string
	}{
		{name: "supported offer", offer: Subprotocol, wantStatus: http.StatusSwitchingProtocols, wantSelect: Subprotocol},
		{name: "supported among others", offer: "other.v2, " + Subprotocol, wantStatus: http.StatusSwitchingProtocols, wantSelect: Subprotocol},
		{name: "only unsupported", offer: "grpc-ws.v2", wantStatus: http.StatusBadRequest},
		{name: "omitted offer", offer: "", wantStatus: http.StatusSwitchingProtocols},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := net.Dial("tcp", u.Host)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			req := "GET /_fw/grpc-ws HTTP/1.1\r\nHost: " + u.Host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
				"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n"
			if tc.offer != "" {
				req += "Sec-WebSocket-Protocol: " + tc.offer + "\r\n"
			}
			if _, err := conn.Write([]byte(req + "\r\n")); err != nil {
				t.Fatal(err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tc.wantStatus {
				t.Errorf("got status %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			if got := resp.Header.Get("Sec-WebSocket-Protocol"); got != tc.wantSelect {
				t.Errorf("got selected protocol %q, want %q", got, tc.wantSelect)
			}
		})
	}
}

// startSelectingServer answers every upgrade with a valid 101 that selects
// the given protocol header value (omitted when empty).
func startSelectingServer(t *testing.T, selected string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			req, err := http.ReadRequest(bufio.NewReader(conn))
			if err == nil {
				resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
					"Sec-WebSocket-Accept: " + computeAcceptKey(req.Header.Get("Sec-WebSocket-Key")) + "\r\n"
				if selected != "" {
					resp += "Sec-WebSocket-Protocol: " + selected + "\r\n"
				}
				_, _ = conn.Write([]byte(resp + "\r\n"))
			}
			_ = conn.Close()
		}
	}()
	return "ws://" + ln.Addr().String() + "/"
}

// TestNativeClientRequiresSelectedSubprotocol mirrors conn_wasm.go: a server
// that does not select grpc-ws.v1 is rejected, and a real Server agrees.
func TestNativeClientRequiresSelectedSubprotocol(t *testing.T) {
	_, realURL := startTestServer(t, NewServer())
	tests := []struct {
		name    string
		url     func(t *testing.T) string
		wantErr string
	}{
		{name: "real server selects", url: func(*testing.T) string { return realURL }},
		{name: "fake selects grpc-ws.v1", url: func(t *testing.T) string { return startSelectingServer(t, Subprotocol) }},
		{name: "fake omits selection", url: func(t *testing.T) string { return startSelectingServer(t, "") }, wantErr: "not negotiated"},
		{name: "fake selects other", url: func(t *testing.T) string { return startSelectingServer(t, "grpc-ws.v2") }, wantErr: "unexpected websocket subprotocol"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Dial(context.Background(), tc.url(t))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("got error %v, want nil", err)
				}
				if err := c.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
				return
			}
			if err == nil {
				_ = c.Close()
				t.Fatal("got nil error, want rejection")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("got error %q, want it to contain %q", err, tc.wantErr)
			}
			var ec *errcode.Error
			if !errors.As(err, &ec) || ec.Code != errcode.RPCBadRequest {
				t.Errorf("got error %v, want coded %v", err, errcode.RPCBadRequest)
			}
		})
	}
}
