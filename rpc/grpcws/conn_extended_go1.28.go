//go:build go1.28 && !js

package grpcws

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"io"
	"net/http"
	"net/url"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func dialExtendedConnect(ctx context.Context, rawURL string, opts dialOptions) (wsConn, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid WebSocket URL", err)
	}
	if u.Scheme != "wss" {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: extended CONNECT requires TLS HTTP/2", nil)
	}
	u.Scheme = "https"
	requestBody := newExtendedRequestBody()
	transportCtx, cancelTransport := context.WithCancel(context.Background())
	stopCancel := context.AfterFunc(ctx, cancelTransport)
	defer stopCancel()
	transport := &http.Transport{ForceAttemptHTTP2: true, HTTP2: &http.HTTP2Config{}, TLSClientConfig: opts.tlsClientConfig}
	request, err := http.NewRequestWithContext(transportCtx, http.MethodConnect, u.String(), requestBody)
	if err != nil {
		cancelTransport()
		return nil, err
	}
	request.Header.Set(":protocol", "websocket")
	request.ContentLength = -1
	request.Header.Set("Sec-WebSocket-Protocol", Subprotocol)
	if opts.origin != "" {
		request.Header.Set("Origin", opts.origin)
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		cancelTransport()
		requestBody.stop()
		transport.CloseIdleConnections()
		return nil, err
	}
	if response.ProtoMajor != 2 || response.StatusCode != http.StatusOK {
		cancelTransport()
		_ = response.Body.Close()
		requestBody.stop()
		transport.CloseIdleConnections()
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: extended CONNECT did not negotiate HTTP/2", nil)
	}
	if response.Header.Get("Sec-WebSocket-Protocol") != Subprotocol {
		cancelTransport()
		_ = response.Body.Close()
		requestBody.stop()
		transport.CloseIdleConnections()
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: websocket subprotocol was not negotiated", nil)
	}
	if opts.maxFrameBytes <= 0 {
		opts.maxFrameBytes = DefaultMaxMessageBytes + 64*1024
	}
	return &extendedClientConn{reader: response.Body, requestBody: requestBody, transport: transport, cancel: cancelTransport, maxFrameBytes: opts.maxFrameBytes}, nil
}

type extendedRequestBody struct {
	frames  chan []byte
	closed  chan struct{}
	once    sync.Once
	current []byte
}

func newExtendedRequestBody() *extendedRequestBody {
	return &extendedRequestBody{frames: make(chan []byte, 1), closed: make(chan struct{})}
}

func (b *extendedRequestBody) Read(p []byte) (int, error) {
	for len(b.current) == 0 {
		select {
		case frame := <-b.frames:
			b.current = frame
		case <-b.closed:
			return 0, io.EOF
		}
	}
	n := copy(p, b.current)
	b.current = b.current[n:]
	return n, nil
}

// Close leaves the request stream open after the 2xx response. Transport calls
// it when response headers arrive, before the bidirectional tunnel is finished.
func (b *extendedRequestBody) Close() error { return nil }
func (b *extendedRequestBody) stop()        { b.once.Do(func() { close(b.closed) }) }

type extendedClientConn struct {
	reader        io.ReadCloser
	requestBody   *extendedRequestBody
	transport     *http.Transport
	cancel        context.CancelFunc
	maxFrameBytes int
	readMu        sync.Mutex
	writeMu       sync.Mutex
	closeOnce     sync.Once
}

func (c *extendedClientConn) Send(payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if len(payload) > c.maxFrameBytes {
		return errcode.New(errcode.RPCTooLarge, "grpcws: websocket frame exceeds max bytes", nil)
	}
	return c.writeFrame(wsOpcodeBinary, payload)
}

func (c *extendedClientConn) writeFrame(opcode byte, payload []byte) error {
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	var header [14]byte
	header[0] = 0x80 | opcode
	n := 2
	switch {
	case len(payload) < 126:
		header[1] = 0x80 | byte(len(payload))
	case len(payload) <= 65535:
		header[1] = 0x80 | 126
		binary.BigEndian.PutUint16(header[2:4], uint16(len(payload)))
		n = 4
	default:
		header[1] = 0x80 | 127
		binary.BigEndian.PutUint64(header[2:10], uint64(len(payload)))
		n = 10
	}
	copy(header[n:n+4], mask[:])
	n += 4
	frame := make([]byte, n+len(payload))
	copy(frame, header[:n])
	for i, value := range payload {
		frame[n+i] = value ^ mask[i&3]
	}
	select {
	case c.requestBody.frames <- frame:
		return nil
	case <-c.requestBody.closed:
		return io.ErrClosedPipe
	}
}

func (c *extendedClientConn) Recv() ([]byte, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	var message []byte
	fragmented := false
	for {
		var header [2]byte
		if _, err := io.ReadFull(c.reader, header[:]); err != nil {
			return nil, err
		}
		fin, opcode := header[0]&0x80 != 0, header[0]&0x0f
		if header[0]&0x70 != 0 || header[1]&0x80 != 0 {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid Extended CONNECT WebSocket frame", nil)
		}
		length := uint64(header[1] & 0x7f)
		if length == 126 {
			var b [2]byte
			if _, err := io.ReadFull(c.reader, b[:]); err != nil {
				return nil, err
			}
			length = uint64(binary.BigEndian.Uint16(b[:]))
		}
		if length == 127 {
			var b [8]byte
			if _, err := io.ReadFull(c.reader, b[:]); err != nil {
				return nil, err
			}
			length = binary.BigEndian.Uint64(b[:])
		}
		if length > uint64(c.maxFrameBytes) {
			return nil, errcode.New(errcode.RPCTooLarge, "grpcws: websocket frame exceeds max bytes", nil)
		}
		if opcode >= 0x8 && (!fin || length > 125) {
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: invalid websocket control frame", nil)
		}
		payload := make([]byte, int(length))
		if _, err := io.ReadFull(c.reader, payload); err != nil {
			return nil, err
		}
		switch opcode {
		case wsOpcodePing:
			c.writeMu.Lock()
			err := c.writeFrame(wsOpcodePong, payload)
			c.writeMu.Unlock()
			if err != nil {
				return nil, err
			}
			continue
		case wsOpcodePong:
			continue
		case wsOpcodeClose:
			return nil, io.EOF
		case wsOpcodeBinary, wsOpcodeText:
			if fragmented {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unexpected websocket data frame during fragment", nil)
			}
			if fin {
				return payload, nil
			}
			fragmented = true
			message = append(message[:0], payload...)
		case wsOpcodeCont:
			if !fragmented {
				return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unexpected websocket continuation frame", nil)
			}
			message = append(message, payload...)
			if len(message) > c.maxFrameBytes {
				return nil, errcode.New(errcode.RPCTooLarge, "grpcws: fragmented websocket message exceeds limit", nil)
			}
			if fin {
				return message, nil
			}
		default:
			return nil, errcode.New(errcode.RPCBadRequest, "grpcws: unsupported websocket opcode", nil)
		}
	}
}

func (c *extendedClientConn) Close() error { return c.closeWithCode(1000, "normal closure") }

func (c *extendedClientConn) closeWithCode(_ uint16, _ string) error {
	c.closeOnce.Do(func() {
		// Canceling the HTTP/2 stream terminates both WebSocket directions.
		c.requestBody.stop()
		_ = c.reader.Close()
		c.cancel()
		c.transport.CloseIdleConnections()
	})
	return nil
}
