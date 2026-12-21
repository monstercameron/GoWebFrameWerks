//go:build !js || !wasm

package grpcws

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type dialOptions struct {
	origin          string
	maxFrameBytes   int
	extendedConnect bool
	tlsClientConfig *tls.Config
}

func dialWS(ctx context.Context, rawURL string, opts dialOptions) (wsConn, error) {
	if opts.extendedConnect {
		return dialExtendedConnect(ctx, rawURL, opts)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid WebSocket URL", err)
	}

	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if u.Scheme == "wss" {
			port = "443"
		} else {
			port = "80"
		}
	}
	addr := net.JoinHostPort(host, port)

	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}

	if u.Scheme == "wss" {
		tlsConn := tls.Client(conn, &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
		})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, err
		}
		conn = tlsConn
	}

	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
	defer stopCancel()

	var keyBytes [16]byte
	if _, err := rand.Read(keyBytes[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	wsKey := base64.StdEncoding.EncodeToString(keyBytes[:])

	reqPath := u.RequestURI()
	if reqPath == "" {
		reqPath = "/"
	}

	var b strings.Builder
	b.WriteString("GET ")
	b.WriteString(reqPath)
	b.WriteString(" HTTP/1.1\r\n")
	b.WriteString("Host: ")
	b.WriteString(u.Host)
	b.WriteString("\r\n")
	b.WriteString("Upgrade: websocket\r\n")
	b.WriteString("Connection: Upgrade\r\n")
	b.WriteString("Sec-WebSocket-Key: ")
	b.WriteString(wsKey)
	b.WriteString("\r\n")
	b.WriteString("Sec-WebSocket-Version: 13\r\n")
	b.WriteString("Sec-WebSocket-Protocol: ")
	b.WriteString(Subprotocol)
	b.WriteString("\r\n")
	if opts.origin != "" {
		b.WriteString("Origin: ")
		b.WriteString(opts.origin)
		b.WriteString("\r\n")
	}
	b.WriteString("\r\n")

	if err := writeAll(conn, []byte(b.String())); err != nil {
		_ = conn.Close()
		return nil, err
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = conn.Close()
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: websocket upgrade rejected with HTTP "+strconv.Itoa(resp.StatusCode), nil)
	}
	if !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") ||
		!headerHasToken(resp.Header, "Connection", "upgrade") ||
		resp.Header.Get("Sec-WebSocket-Accept") != computeAcceptKey(wsKey) {
		_ = conn.Close()
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid websocket 101 handshake response", nil)
	}
	if proto := strings.TrimSpace(resp.Header.Get("Sec-WebSocket-Protocol")); proto != Subprotocol {
		_ = conn.Close()
		if proto == "" {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: websocket subprotocol was not negotiated", nil)
		}
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unexpected websocket subprotocol "+proto, nil)
	}

	return newWSFrameConn(conn, br, true, opts.maxFrameBytes), nil
}
