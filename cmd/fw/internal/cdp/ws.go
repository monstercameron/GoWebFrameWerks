package cdp

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// DefaultMaxMessageBytes bounds one protocol message. A full-page screenshot is
// a few megabytes of base64, so the limit is generous but finite.
const DefaultMaxMessageBytes = 64 << 20

// errMessageTooLarge is returned by transports for a message over the limit.
var errMessageTooLarge = errors.New("message exceeds the size limit")

// transport carries whole protocol messages. WebSocket and pipe connections
// implement it; the Client does not know which one it has.
type transport interface {
	// ReadMessage blocks for the next whole message.
	ReadMessage() ([]byte, error)
	// WriteMessage sends one message; calls may come from many goroutines.
	WriteMessage(msg []byte) error
	// Close releases the connection and unblocks ReadMessage.
	Close() error
}

// wsConn is a minimal RFC 6455 client over a loopback TCP connection.
type wsConn struct {
	conn net.Conn
	br   *bufio.Reader
	max  int

	wmu    sync.Mutex
	closed bool
}

var _ transport = (*wsConn)(nil)

// loopbackHost reports whether host names this machine's loopback interface.
func loopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1", "[::1]":
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// dialWS connects to a ws:// URL on loopback and completes the handshake.
func dialWS(ctx context.Context, rawURL string, maxMessage int) (*wsConn, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "ws" || u.Host == "" {
		return nil, newError(CodeConnect, "invalid DevTools URL "+rawURL, err)
	}
	if !loopbackHost(u.Hostname()) {
		return nil, newError(CodeConnect, "refusing to connect to non-loopback DevTools host "+u.Hostname(), nil)
	}
	if maxMessage <= 0 {
		maxMessage = DefaultMaxMessageBytes
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", u.Host)
	if err != nil {
		return nil, newError(CodeConnect, "dial "+u.Host, err)
	}
	ws := &wsConn{conn: conn, br: bufio.NewReaderSize(conn, 64<<10), max: maxMessage}
	if err := ws.handshake(ctx, u); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return ws, nil
}

func (w *wsConn) handshake(ctx context.Context, u *url.URL) error {
	var keyRaw [16]byte
	if _, err := rand.Read(keyRaw[:]); err != nil {
		return newError(CodeConnect, "generate handshake key", err)
	}
	key := base64.StdEncoding.EncodeToString(keyRaw[:])
	if dl, ok := ctx.Deadline(); ok {
		_ = w.conn.SetDeadline(dl)
	} else {
		_ = w.conn.SetDeadline(time.Now().Add(10 * time.Second))
	}
	defer func() { _ = w.conn.SetDeadline(time.Time{}) }()

	// No Origin header: Chrome refuses browser-style cross-origin clients.
	req := "GET " + u.RequestURI() + " HTTP/1.1\r\n" +
		"Host: " + u.Host + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if _, err := io.WriteString(w.conn, req); err != nil {
		return newError(CodeConnect, "write handshake", err)
	}
	status, err := w.br.ReadString('\n')
	if err != nil {
		return newError(CodeConnect, "read handshake status", err)
	}
	if !strings.HasPrefix(status, "HTTP/1.1 101") {
		return newError(CodeConnect, "DevTools endpoint refused the upgrade: "+strings.TrimSpace(status), nil)
	}
	sum := sha1.Sum([]byte(key + wsGUID))
	want := base64.StdEncoding.EncodeToString(sum[:])
	accepted := false
	for {
		line, err := w.br.ReadString('\n')
		if err != nil {
			return newError(CodeConnect, "read handshake headers", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, _ := strings.Cut(line, ":")
		if strings.EqualFold(name, "Sec-WebSocket-Accept") && strings.TrimSpace(value) == want {
			accepted = true
		}
	}
	if !accepted {
		return newError(CodeConnect, "DevTools endpoint sent a bad Sec-WebSocket-Accept", nil)
	}
	return nil
}

// ReadMessage returns the next text message, answering pings and joining
// fragments. A close frame yields io.EOF.
func (w *wsConn) ReadMessage() ([]byte, error) {
	var msg []byte
	inMessage := false
	for {
		op, fin, payload, err := w.readFrame(len(msg))
		if err != nil {
			return nil, err
		}
		switch op {
		case 0x8:
			return nil, io.EOF
		case 0x9:
			if err := w.writeFrame(0xA, payload); err != nil {
				return nil, err
			}
			continue
		case 0xA:
			continue
		case 0x1, 0x2:
			if inMessage {
				return nil, errors.New("websocket: new data frame inside a fragmented message")
			}
			inMessage = !fin
			msg = append(msg[:0], payload...)
		case 0x0:
			if !inMessage {
				return nil, errors.New("websocket: continuation frame without a message")
			}
			msg = append(msg, payload...)
			if fin {
				inMessage = false
			}
		default:
			return nil, fmt.Errorf("websocket: unknown opcode %#x", op)
		}
		if !inMessage {
			return msg, nil
		}
	}
}

// readFrame reads one frame. have is the size of the message assembled so far,
// so the limit applies to the whole message and not to one fragment.
func (w *wsConn) readFrame(have int) (op byte, fin bool, payload []byte, err error) {
	var hdr [2]byte
	if _, err = io.ReadFull(w.br, hdr[:]); err != nil {
		return 0, false, nil, err
	}
	fin = hdr[0]&0x80 != 0
	op = hdr[0] & 0x0F
	masked := hdr[1]&0x80 != 0
	length := uint64(hdr[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err = io.ReadFull(w.br, ext[:]); err != nil {
			return 0, false, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err = io.ReadFull(w.br, ext[:]); err != nil {
			return 0, false, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	if length > uint64(w.max) || uint64(have)+length > uint64(w.max) {
		return 0, false, nil, errMessageTooLarge
	}
	var mask [4]byte
	if masked {
		if _, err = io.ReadFull(w.br, mask[:]); err != nil {
			return 0, false, nil, err
		}
	}
	payload = make([]byte, length)
	if _, err = io.ReadFull(w.br, payload); err != nil {
		return 0, false, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return op, fin, payload, nil
}

// WriteMessage sends msg as one masked text frame.
func (w *wsConn) WriteMessage(msg []byte) error {
	return w.writeFrame(0x1, msg)
}

// writeFrame sends one masked frame; client frames must be masked (RFC 6455 5.3).
func (w *wsConn) writeFrame(op byte, payload []byte) error {
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	hdr := make([]byte, 0, 14)
	hdr = append(hdr, 0x80|op)
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		hdr = append(hdr, 0x80|127)
		hdr = append(hdr, ext[:]...)
	}
	hdr = append(hdr, mask[:]...)
	masked := make([]byte, len(payload))
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	if w.closed {
		return net.ErrClosed
	}
	if _, err := w.conn.Write(hdr); err != nil {
		return err
	}
	_, err := w.conn.Write(masked)
	return err
}

// Close sends a close frame when it can and closes the socket.
func (w *wsConn) Close() error {
	w.wmu.Lock()
	if w.closed {
		w.wmu.Unlock()
		return nil
	}
	w.closed = true
	// A masked, empty close frame; written under the lock so it cannot
	// interleave with a data frame.
	_ = w.conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = w.conn.Write([]byte{0x88, 0x80, 0, 0, 0, 0})
	w.wmu.Unlock()
	return w.conn.Close()
}
