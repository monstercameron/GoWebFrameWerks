//go:build !js || !wasm

package grpcws

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/peerctx"
)

const defaultWSWriteTimeout = 15 * time.Second

// wsCloseLinger bounds how long a socket closed with an error code keeps
// reading and discarding, so the peer can receive the close frame.
const wsCloseLinger = time.Second

const (
	wsOpcodeCont   byte = 0x0
	wsOpcodeText   byte = 0x1
	wsOpcodeBinary byte = 0x2
	wsOpcodeClose  byte = 0x8
	wsOpcodePing   byte = 0x9
	wsOpcodePong   byte = 0xA

	wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
)

type wsConn interface {
	Send(data []byte) error
	Recv() ([]byte, error)
	Close() error
}

type wsCloser interface {
	closeWithCode(uint16, string) error
}

func closeWS(ws wsConn, code uint16, reason string) {
	if c, ok := ws.(wsCloser); ok {
		_ = c.closeWithCode(code, reason)
		return
	}
	_ = ws.Close()
}

type wsFrameConn struct {
	conn          net.Conn
	r             *bufio.Reader
	isClient      bool
	maxFrameBytes int
	writeTimeout  time.Duration

	writeMu sync.Mutex
	closed  atomic.Bool
}

func newWSFrameConn(conn net.Conn, r *bufio.Reader, isClient bool, maxFrameBytes int) *wsFrameConn {
	if r == nil {
		r = bufio.NewReader(conn)
	}
	if maxFrameBytes <= 0 {
		maxFrameBytes = DefaultMaxMessageBytes + 64*1024
	}
	return &wsFrameConn{
		conn:          conn,
		r:             r,
		isClient:      isClient,
		maxFrameBytes: maxFrameBytes,
		writeTimeout:  defaultWSWriteTimeout,
	}
}

func computeAcceptKey(clientKey string) string {
	h := sha1.New()
	_, _ = io.WriteString(h, clientKey)
	_, _ = io.WriteString(h, wsGUID)
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func (c *wsFrameConn) Send(data []byte) error {
	if c.closed.Load() {
		return net.ErrClosed
	}
	return c.writeFrame(wsOpcodeBinary, data)
}

func (c *wsFrameConn) Recv() ([]byte, error) {
	var msgBuf []byte
	inFragment := false

	for {
		fin, opcode, payload, err := c.readFrame()
		if err != nil {
			return nil, err
		}
		if c.closed.Load() {
			return nil, net.ErrClosed
		}
		if opcode >= 0x8 {
			switch opcode {
			case wsOpcodePing:
				_ = c.writeFrame(wsOpcodePong, payload)
			case wsOpcodePong:
				// Keepalive pong received.
			case wsOpcodeClose:
				_ = c.closeWithCode(1000, "")
				return nil, io.EOF
			default:
				_ = c.closeWithCode(1002, "unsupported control opcode")
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unsupported websocket control opcode", nil)
			}
			continue
		}

		switch opcode {
		case wsOpcodeBinary, wsOpcodeText:
			if inFragment {
				_ = c.closeWithCode(1002, "unexpected data frame during fragment")
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unexpected websocket data frame during fragment", nil)
			}
			if fin {
				return payload, nil
			}
			inFragment = true
			msgBuf = append(msgBuf[:0], payload...)
		case wsOpcodeCont:
			if !inFragment {
				_ = c.closeWithCode(1002, "unexpected continuation frame")
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unexpected websocket continuation frame", nil)
			}
			if len(msgBuf)+len(payload) > c.maxFrameBytes {
				_ = c.closeWithCode(1009, "message too large")
				return nil, errcode.New(errcode.RPCTooLarge, "grpcws: fragmented websocket message exceeds limit", nil)
			}
			msgBuf = append(msgBuf, payload...)
			if fin {
				out := make([]byte, len(msgBuf))
				copy(out, msgBuf)
				return out, nil
			}
		default:
			_ = c.closeWithCode(1002, "unsupported opcode")
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unsupported websocket opcode", nil)
		}
	}
}

func (c *wsFrameConn) Close() error {
	return c.closeWithCode(1000, "normal closure")
}

func (c *wsFrameConn) closeWithCode(code uint16, reason string) error {
	c.writeMu.Lock()
	if !c.closed.CompareAndSwap(false, true) {
		c.writeMu.Unlock()
		return nil
	}
	werr := c.writeCloseFrameLocked(code, reason)
	c.writeMu.Unlock()
	if hc, ok := c.conn.(interface{ CloseWrite() error }); ok && werr == nil && code != 1000 && hc.CloseWrite() == nil {
		// Closing a TCP socket that still has unread data resets it. The reset
		// fails the peer's writes, so it may drop the socket before it reads the
		// close code. Read what is left until the peer closes, for at most
		// wsCloseLinger.
		_ = c.conn.SetReadDeadline(time.Now().Add(wsCloseLinger))
		go func() {
			_, _ = io.Copy(io.Discard, c.conn)
			_ = c.conn.Close()
		}()
		return nil
	}
	return c.conn.Close()
}

func (c *wsFrameConn) readFrame() (fin bool, opcode byte, payload []byte, err error) {
	var hdr [2]byte
	if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
		return false, 0, nil, err
	}
	if hdr[0]&0x70 != 0 {
		_ = c.closeWithCode(1002, "reserved bits set")
		return false, 0, nil, errcode.New(errcode.RPCBadRequest, "grpcws: websocket reserved bits set", nil)
	}
	fin = hdr[0]&0x80 != 0
	opcode = hdr[0] & 0x0f
	masked := hdr[1]&0x80 != 0
	plen := uint64(hdr[1] & 0x7f)

	if opcode >= 0x8 {
		if !fin || plen > 125 {
			_ = c.closeWithCode(1002, "invalid control frame")
			return false, 0, nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid websocket control frame", nil)
		}
	}

	switch plen {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(c.r, ext[:]); err != nil {
			return false, 0, nil, err
		}
		plen = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(c.r, ext[:]); err != nil {
			return false, 0, nil, err
		}
		plen = binary.BigEndian.Uint64(ext[:])
		if plen&(1<<63) != 0 {
			_ = c.closeWithCode(1002, "invalid 64-bit length")
			return false, 0, nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid websocket 64-bit length", nil)
		}
	}

	if plen > uint64(c.maxFrameBytes) {
		_ = c.closeWithCode(1009, "frame too large")
		return false, 0, nil, errcode.New(errcode.RPCTooLarge, "grpcws: websocket frame exceeds max bytes", nil)
	}

	if c.isClient && masked {
		_ = c.closeWithCode(1002, "server frame must not be masked")
		return false, 0, nil, errcode.New(errcode.RPCBadRequest, "grpcws: masked frame received from server", nil)
	}
	if !c.isClient && !masked {
		_ = c.closeWithCode(1002, "client frame must be masked")
		return false, 0, nil, errcode.New(errcode.RPCBadRequest, "grpcws: unmasked frame received from client", nil)
	}

	var maskKey [4]byte
	if masked {
		if _, err := io.ReadFull(c.r, maskKey[:]); err != nil {
			return false, 0, nil, err
		}
	}

	if plen > 0 {
		payload = make([]byte, int(plen))
		if _, err := io.ReadFull(c.r, payload); err != nil {
			return false, 0, nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= maskKey[i&3]
			}
		}
	}
	return fin, opcode, payload, nil
}

func (c *wsFrameConn) writeCloseFrame(code uint16, reason string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed.Load() {
		return net.ErrClosed
	}
	return c.writeCloseFrameLocked(code, reason)
}

func (c *wsFrameConn) writeCloseFrameLocked(code uint16, reason string) error {
	var buf [125]byte
	binary.BigEndian.PutUint16(buf[:2], code)
	n := 2
	if reason != "" {
		if len(reason) > 123 {
			reason = reason[:123]
		}
		n += copy(buf[2:], reason)
	}
	return c.writeFrameLocked(wsOpcodeClose, buf[:n])
}

func (c *wsFrameConn) writeFrame(opcode byte, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed.Load() {
		return net.ErrClosed
	}
	return c.writeFrameLocked(opcode, payload)
}

func (c *wsFrameConn) writeFrameLocked(opcode byte, payload []byte) error {
	var hdr [14]byte
	hdr[0] = 0x80 | opcode
	n := 2
	plen := len(payload)
	switch {
	case plen < 126:
		hdr[1] = byte(plen)
	case plen <= 0xffff:
		hdr[1] = 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(plen))
		n = 4
	default:
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(plen))
		n = 10
	}

	var maskKey [4]byte
	if c.isClient {
		hdr[1] |= 0x80
		if _, err := rand.Read(maskKey[:]); err != nil {
			return err
		}
		copy(hdr[n:n+4], maskKey[:])
		n += 4
	}

	frame := make([]byte, n+plen)
	copy(frame[:n], hdr[:n])
	copy(frame[n:], payload)
	if c.isClient && plen > 0 {
		body := frame[n:]
		for i := range body {
			body[i] ^= maskKey[i&3]
		}
	}
	timeout := c.writeTimeout
	if timeout <= 0 {
		timeout = defaultWSWriteTimeout
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(timeout))
	if err := writeAll(c.conn, frame); err != nil {
		return err
	}
	// The deadline is for this frame, not for the silence after it: TLS writes
	// records of its own while the connection is idle.
	_ = c.conn.SetWriteDeadline(time.Time{})
	return nil
}

func writeAll(w io.Writer, buf []byte) error {
	for len(buf) > 0 {
		n, err := w.Write(buf)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		buf = buf[n:]
	}
	return nil
}

func headerHasToken(h http.Header, key, token string) bool {
	for _, val := range h.Values(key) {
		for part := range strings.SplitSeq(val, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func headerHasExactToken(h http.Header, key, token string) bool {
	for _, val := range h.Values(key) {
		for part := range strings.SplitSeq(val, ",") {
			if strings.TrimSpace(part) == token {
				return true
			}
		}
	}
	return false
}

func normalizeHostPort(host, scheme string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	defaultPort := "80"
	if strings.EqualFold(scheme, "https") {
		defaultPort = "443"
	}
	h, p, err := net.SplitHostPort(host)
	if err != nil {
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
			host = host[1 : len(host)-1]
		}
		return strings.ToLower(net.JoinHostPort(host, defaultPort))
	}
	if p == "" {
		p = defaultPort
	}
	return strings.ToLower(net.JoinHostPort(h, p))
}

func isOriginAllowed(origin, reqHost string, isTLS bool, allowed []string, requireOrigin bool) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return !requireOrigin
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if len(allowed) > 0 {
		normalized := u.Scheme + "://" + u.Host
		normHost := normalizeHostPort(u.Host, u.Scheme)
		for _, ao := range allowed {
			if ao == "*" || strings.EqualFold(ao, origin) || strings.EqualFold(ao, normalized) {
				return true
			}
			if au, aErr := url.Parse(strings.TrimSpace(ao)); aErr == nil && au.Host != "" && strings.EqualFold(au.Scheme, u.Scheme) {
				if normalizeHostPort(au.Host, au.Scheme) == normHost {
					return true
				}
			}
		}
		return false
	}
	expectedScheme := "http"
	if isTLS {
		expectedScheme = "https"
	}
	if !strings.EqualFold(u.Scheme, expectedScheme) {
		return false
	}
	normOriginHost := normalizeHostPort(u.Host, u.Scheme)
	normReqHost := normalizeHostPort(reqHost, expectedScheme)
	return normOriginHost != "" && normReqHost != "" && normOriginHost == normReqHost
}

func acceptWebSocket(w http.ResponseWriter, r *http.Request, allowedOrigins []string, requireOrigin bool, maxFrameBytes int) (wsConn, error) {
	return acceptWebSocketPeer(w, r, allowedOrigins, requireOrigin, false, maxFrameBytes)
}

// originView returns the host and TLS state the same-host Origin check compares
// against: the validated external endpoint when resolved is set and
// app.ResolvePeer stored one, else r.Host and the connection's TLS state.
func originView(r *http.Request, resolved bool) (string, bool) {
	if resolved {
		if p, ok := peerctx.From(r.Context()); ok {
			return p.Host, p.Scheme == "https"
		}
	}
	return r.Host, r.TLS != nil
}

// acceptWebSocketPeer accepts an HTTP/1.1 Upgrade or an RFC 8441 HTTP/2
// Extended CONNECT. Both paths run the same Origin check, against the
// validated external endpoint when resolved is set.
func acceptWebSocketPeer(w http.ResponseWriter, r *http.Request, allowedOrigins []string, requireOrigin, resolved bool, maxFrameBytes int) (wsConn, error) {
	if r.ProtoMajor == 2 && r.Method == http.MethodConnect && r.Header.Get(":protocol") == "websocket" {
		return acceptExtendedWebSocket(w, r, allowedOrigins, requireOrigin, resolved, maxFrameBytes)
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: websocket upgrade requires GET", nil)
	}
	viewHost, viewTLS := originView(r, resolved)
	if !isOriginAllowed(r.Header.Get("Origin"), viewHost, viewTLS, allowedOrigins, requireOrigin) {
		http.Error(w, "cross-origin websocket rejected", http.StatusForbidden)
		return nil, errcode.New(errcode.RPCCSRF, "grpcws: cross-origin websocket rejected", nil)
	}
	if !headerHasToken(r.Header, "Connection", "upgrade") ||
		!strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") ||
		strings.TrimSpace(r.Header.Get("Sec-WebSocket-Version")) != "13" {
		http.Error(w, "invalid websocket upgrade headers", http.StatusBadRequest)
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid websocket upgrade headers", nil)
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if key == "" {
		http.Error(w, "missing Sec-WebSocket-Key", http.StatusBadRequest)
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: missing Sec-WebSocket-Key", nil)
	}
	hasSubprotocol := r.Header.Get("Sec-WebSocket-Protocol") != ""
	if hasSubprotocol && !headerHasExactToken(r.Header, "Sec-WebSocket-Protocol", Subprotocol) {
		http.Error(w, "unsupported websocket subprotocol", http.StatusBadRequest)
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unsupported websocket subprotocol", nil)
	}

	rc := http.NewResponseController(w)
	conn, rw, err := rc.Hijack()
	if err != nil {
		http.Error(w, "websocket hijack failed", http.StatusInternalServerError)
		return nil, errcode.New(errcode.RPCInternal, "grpcws: websocket hijack failed", err)
	}

	accept := computeAcceptKey(key)
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n"
	if hasSubprotocol {
		resp += "Sec-WebSocket-Protocol: " + Subprotocol + "\r\n"
	}
	resp += "\r\n"
	if _, err := rw.WriteString(resp); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := rw.Flush(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return newWSFrameConn(conn, rw.Reader, false, maxFrameBytes), nil
}

func acceptExtendedWebSocket(w http.ResponseWriter, r *http.Request, allowedOrigins []string, requireOrigin, resolved bool, maxFrameBytes int) (wsConn, error) {
	viewHost, viewTLS := originView(r, resolved)
	if r.Header.Get(":protocol") != "websocket" || !isOriginAllowed(r.Header.Get("Origin"), viewHost, viewTLS, allowedOrigins, requireOrigin) {
		http.Error(w, "cross-origin or invalid extended WebSocket", http.StatusForbidden)
		return nil, errcode.New(errcode.RPCCSRF, "grpcws: invalid extended WebSocket origin", nil)
	}
	if r.ProtoMajor != 2 || r.Method != http.MethodConnect {
		http.Error(w, "extended WebSocket requires HTTP/2 CONNECT", http.StatusBadRequest)
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid extended WebSocket request", nil)
	}
	if !headerHasExactToken(r.Header, "Sec-WebSocket-Protocol", Subprotocol) {
		http.Error(w, "unsupported websocket subprotocol", http.StatusBadRequest)
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unsupported websocket subprotocol", nil)
	}
	if r.TLS == nil || r.TLS.NegotiatedProtocol != "h2" {
		http.Error(w, "extended WebSocket requires TLS HTTP/2", http.StatusHTTPVersionNotSupported)
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: extended WebSocket requires TLS HTTP/2", nil)
	}
	w.Header().Set("Sec-WebSocket-Protocol", Subprotocol)
	w.WriteHeader(http.StatusOK)
	controller := http.NewResponseController(w)
	if err := controller.Flush(); err != nil {
		return nil, err
	}
	return &extendedWSConn{ctx: r.Context(), body: r.Body, writer: w, controller: controller, maxFrameBytes: maxFrameBytes}, nil
}

// extendedWSConn carries RFC 6455 frames in an HTTP/2 Extended CONNECT stream.
// The request body is the incoming direction and ResponseWriter is the outgoing
// direction; the handler owns the stream lifetime.
type extendedWSConn struct {
	ctx           context.Context
	body          io.ReadCloser
	writer        http.ResponseWriter
	controller    *http.ResponseController
	maxFrameBytes int
	writeMu       sync.Mutex
	closed        atomic.Bool
}

func (c *extendedWSConn) Send(data []byte) error { return c.writeFrame(wsOpcodeBinary, data) }

func (c *extendedWSConn) Recv() ([]byte, error) {
	var message []byte
	fragmented := false
	for {
		var h [2]byte
		if _, err := io.ReadFull(c.body, h[:]); err != nil {
			return nil, err
		}
		if h[0]&0x70 != 0 || h[1]&0x80 == 0 {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid extended WebSocket frame", nil)
		}
		fin, opcode := h[0]&0x80 != 0, h[0]&0x0f
		length := uint64(h[1] & 0x7f)
		if length == 126 {
			var b [2]byte
			if _, err := io.ReadFull(c.body, b[:]); err != nil {
				return nil, err
			}
			length = uint64(binary.BigEndian.Uint16(b[:]))
		}
		if length == 127 {
			var b [8]byte
			if _, err := io.ReadFull(c.body, b[:]); err != nil {
				return nil, err
			}
			length = binary.BigEndian.Uint64(b[:])
			if length&(1<<63) != 0 {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid websocket length", nil)
			}
		}
		if opcode >= wsOpcodeClose && (!fin || length > 125) {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid WebSocket control frame", nil)
		}
		if length > uint64(c.maxFrameBytes) || uint64(len(message))+length > uint64(c.maxFrameBytes) {
			return nil, errcode.New(errcode.RPCTooLarge, "grpcws: websocket message exceeds max bytes", nil)
		}
		var mask [4]byte
		if _, err := io.ReadFull(c.body, mask[:]); err != nil {
			return nil, err
		}
		payload := make([]byte, int(length))
		if _, err := io.ReadFull(c.body, payload); err != nil {
			return nil, err
		}
		for i := range payload {
			payload[i] ^= mask[i&3]
		}
		switch opcode {
		case wsOpcodePing:
			if err := c.writeFrame(wsOpcodePong, payload); err != nil {
				return nil, err
			}
			continue
		case wsOpcodePong:
			continue
		case wsOpcodeClose:
			_ = c.writeFrame(wsOpcodeClose, payload)
			return nil, io.EOF
		case wsOpcodeBinary, wsOpcodeText:
			if fragmented {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unexpected WebSocket data frame during fragment", nil)
			}
			message = append(message[:0], payload...)
			fragmented = !fin
			if fin {
				return message, c.ctx.Err()
			}
		case wsOpcodeCont:
			if !fragmented {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unexpected WebSocket continuation frame", nil)
			}
			message = append(message, payload...)
			if fin {
				return message, c.ctx.Err()
			}
		default:
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unsupported extended WebSocket opcode", nil)
		}
	}
}

func (c *extendedWSConn) Close() error { return c.closeWithCode(1000, "normal closure") }

func (c *extendedWSConn) closeWithCode(code uint16, reason string) error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	payload := make([]byte, 2+len(reason))
	binary.BigEndian.PutUint16(payload, code)
	copy(payload[2:], reason)
	err := c.writeFrame(wsOpcodeClose, payload)
	closeErr := c.body.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (c *extendedWSConn) writeFrame(opcode byte, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.ctx.Err() != nil {
		return c.ctx.Err()
	}
	if len(payload) > c.maxFrameBytes {
		return errcode.New(errcode.RPCTooLarge, "grpcws: websocket frame exceeds max bytes", nil)
	}
	var frame []byte
	frame = append(frame, 0x80|opcode)
	switch {
	case len(payload) < 126:
		frame = append(frame, byte(len(payload)))
	case len(payload) <= 65535:
		frame = append(frame, 126, byte(len(payload)>>8), byte(len(payload)))
	default:
		frame = append(frame, 127, 0, 0, 0, 0, 0, 0, 0, 0)
		binary.BigEndian.PutUint64(frame[len(frame)-8:], uint64(len(payload)))
	}
	frame = append(frame, payload...)
	if err := writeAll(c.writer, frame); err != nil {
		return err
	}
	return c.controller.Flush()
}
