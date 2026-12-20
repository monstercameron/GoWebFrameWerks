package cdp

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
)

func TestDialRejectsBadTargets(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{"non-loopback host", "ws://example.com:9222/devtools/browser/x"},
		{"non-loopback address", "ws://192.0.2.1:9222/devtools/browser/x"},
		{"not a websocket URL", "http://127.0.0.1:9222/"},
		{"empty host", "ws:///devtools"},
		{"unparsable", "ws://[::1/x"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Dial(context.Background(), tc.url)
			if CodeOf(err) != CodeConnect {
				t.Fatalf("got %v, want FW-CDP-CONNECT", err)
			}
		})
	}
}

func TestDialRefusedConnection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nothing listens on addr any more
	if _, err := Dial(context.Background(), "ws://"+addr+"/devtools/browser/x"); CodeOf(err) != CodeConnect {
		t.Fatalf("got %v, want FW-CDP-CONNECT", err)
	}
}

// rawServer answers each connection with the given bytes after reading the request.
func rawServer(t *testing.T, response string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				br := bufio.NewReader(conn)
				for {
					line, err := br.ReadString('\n')
					if err != nil || line == "\r\n" {
						break
					}
				}
				_, _ = conn.Write([]byte(response))
			}()
		}
	}()
	return "ws://" + ln.Addr().String() + "/devtools/browser/x"
}

func TestDialHandshakeFailures(t *testing.T) {
	tests := []struct {
		name     string
		response string
		want     string
	}{
		{"upgrade refused", "HTTP/1.1 403 Forbidden\r\n\r\n", "refused the upgrade"},
		{"bad accept key", "HTTP/1.1 101 Switching Protocols\r\nSec-WebSocket-Accept: wrong\r\n\r\n", "bad Sec-WebSocket-Accept"},
		{"truncated headers", "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n", "read handshake headers"},
		{"no status line", "", "read handshake status"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Dial(context.Background(), rawServer(t, tc.response))
			if CodeOf(err) != CodeConnect || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want FW-CDP-CONNECT containing %q", err, tc.want)
			}
		})
	}
}

func TestLoopbackHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{"127.0.0.1", true}, {"localhost", true}, {"LOCALHOST", true}, {"::1", true}, {"[::1]", true},
		{"127.5.5.5", true}, {"0.0.0.0", false}, {"10.0.0.1", false}, {"example.com", false}, {"", false},
	}
	for _, tc := range tests {
		if got := loopbackHost(tc.host); got != tc.want {
			t.Errorf("loopbackHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}
