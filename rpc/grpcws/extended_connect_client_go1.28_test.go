//go:build go1.28 && !js

package grpcws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExtendedConnectDoesNotAcceptHTTP1Fallback(t *testing.T) {
	protocol := make(chan string, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		protocol <- r.Proto
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	tlsConfig := server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	wsURL := "wss" + strings.TrimPrefix(server.URL, "https")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, err := dialWS(ctx, wsURL, dialOptions{
		extendedConnect: true,
		tlsClientConfig: tlsConfig,
		maxFrameBytes:   DefaultMaxMessageBytes + 64*1024,
	})
	if conn != nil {
		_ = conn.Close()
		t.Fatal("Extended CONNECT dial succeeded against HTTP/1.1-only server")
	}
	if err == nil {
		t.Fatal("Extended CONNECT dial returned nil error against HTTP/1.1-only server")
	}
	select {
	case proto := <-protocol:
		t.Fatalf("HTTP/1.1 fallback reached the server using %q", proto)
	default:
	}
}
