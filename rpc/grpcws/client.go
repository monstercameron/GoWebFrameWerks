package grpcws

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type clientConfig struct {
	maxMessageBytes int
	compress        bool
	reconnect       bool
	initialBackoff  time.Duration
	maxBackoff      time.Duration
	maxRetries      int
	pingInterval    time.Duration
	origin          string
}

// ClientOption configures a Client created by Dial.
type ClientOption func(*clientConfig)

// WithMaxMessageBytes sets the maximum per-message LPM payload size in bytes.
func WithMaxMessageBytes(n int) ClientOption {
	return func(c *clientConfig) {
		if n > 0 {
			c.maxMessageBytes = n
		}
	}
}

// WithCompression enables or disables gzip compression on outbound LPM frames.
func WithCompression(enabled bool) ClientOption {
	return func(c *clientConfig) {
		c.compress = enabled
	}
}

// WithReconnect enables automatic exponential-backoff reconnection when the
// underlying WebSocket connection drops unexpectedly.
func WithReconnect(initialBackoff, maxBackoff time.Duration, maxRetries int) ClientOption {
	return func(c *clientConfig) {
		c.reconnect = true
		if initialBackoff > 0 {
			c.initialBackoff = initialBackoff
		}
		if maxBackoff > 0 {
			c.maxBackoff = maxBackoff
		}
		if maxRetries > 0 {
			c.maxRetries = maxRetries
		}
	}
}

// WithPingInterval sets the periodic FramePing keepalive interval.
func WithPingInterval(d time.Duration) ClientOption {
	return func(c *clientConfig) {
		if d > 0 {
			c.pingInterval = d
		}
	}
}

// WithOrigin sets the HTTP Origin header sent on native WebSocket upgrades.
func WithOrigin(origin string) ClientOption {
	return func(c *clientConfig) {
		c.origin = origin
	}
}

// Client multiplexes concurrent unary and streaming gRPC calls over a single
// persistent WebSocket connection.
type Client struct {
	wsURL string
	cfg   clientConfig

	nextStreamID atomic.Uint32

	mu           sync.Mutex
	conn         wsConn
	connReadyCh  chan struct{}
	reconnecting bool
	closed       bool
	streams      map[uint32]*clientStream

	sendMu  sync.Mutex
	closeCh chan struct{}
	wg      sync.WaitGroup
}

// Dial connects to a grpcws WebSocket endpoint and starts the multiplex read loop.
func Dial(ctx context.Context, wsURL string, opts ...ClientOption) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateWSURL(wsURL); err != nil {
		return nil, err
	}

	cfg := clientConfig{
		maxMessageBytes: DefaultMaxMessageBytes,
		initialBackoff:  250 * time.Millisecond,
		maxBackoff:      30 * time.Second,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.maxBackoff < cfg.initialBackoff {
		cfg.maxBackoff = cfg.initialBackoff
	}

	conn, err := dialWS(ctx, wsURL, dialOptions{
		origin:        cfg.origin,
		maxFrameBytes: cfg.maxMessageBytes + 64*1024,
	})
	if err != nil {
		return nil, err
	}

	readyCh := make(chan struct{})
	close(readyCh)

	c := &Client{
		wsURL:       wsURL,
		cfg:         cfg,
		conn:        conn,
		connReadyCh: readyCh,
		streams:     make(map[uint32]*clientStream),
		closeCh:     make(chan struct{}),
	}

	c.wg.Add(1)
	go c.readLoop()

	if cfg.pingInterval > 0 {
		c.wg.Add(1)
		go c.pingLoop()
	}

	return c, nil
}

// Close terminates the underlying WebSocket connection, fails all in-flight
// streams, and waits for all Client-owned goroutines to exit.
func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.wg.Wait()
		return nil
	}
	c.closed = true
	conn := c.conn
	c.conn = nil
	if c.reconnecting && c.connReadyCh != nil {
		close(c.connReadyCh)
		c.connReadyCh = nil
	}
	close(c.closeCh)
	active := make([]*clientStream, 0, len(c.streams))
	for id, cs := range c.streams {
		active = append(active, cs)
		delete(c.streams, id)
	}
	c.mu.Unlock()

	termErr := NewStatus(Canceled, "client closed")
	for _, cs := range active {
		cs.failTransport(termErr)
	}

	var closeErr error
	if conn != nil {
		closeErr = conn.Close()
	}
	c.wg.Wait()
	return closeErr
}

func (c *Client) readLoop() {
	defer c.wg.Done()

	for {
		c.mu.Lock()
		conn := c.conn
		closed := c.closed
		c.mu.Unlock()
		if closed || conn == nil {
			return
		}

		raw, err := conn.Recv()
		if err != nil {
			_ = conn.Close()
			c.failAllStreams(NewStatus(Unavailable, "transport closed: "+err.Error()))

			if !c.cfg.reconnect || c.isClosed() {
				c.markClosedOnDrop()
				return
			}
			if !c.reconnectLoop() {
				return
			}
			continue
		}

		frame, err := DecodeFrame(raw, c.cfg.maxMessageBytes+64*1024)
		if err != nil {
			continue
		}
		c.dispatchFrame(frame)
	}
}

func (c *Client) pingLoop() {
	defer c.wg.Done()
	ticker := time.NewTicker(c.cfg.pingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-c.closeCh:
			return
		case <-ticker.C:
			_ = c.sendFrame(Frame{Type: FramePing})
		}
	}
}

func (c *Client) reconnectLoop() bool {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	c.conn = nil
	c.reconnecting = true
	c.connReadyCh = make(chan struct{})
	c.mu.Unlock()

	dialCtx, cancelDial := context.WithCancel(context.Background())
	dialDone := make(chan struct{})
	var watchWG sync.WaitGroup
	watchWG.Add(1)
	go func() {
		defer watchWG.Done()
		select {
		case <-c.closeCh:
			cancelDial()
		case <-dialDone:
		}
	}()
	defer func() {
		close(dialDone)
		cancelDial()
		watchWG.Wait()
	}()

	delay := c.cfg.initialBackoff
	attempt := 0
	for {
		attempt++
		if c.cfg.maxRetries > 0 && attempt > c.cfg.maxRetries {
			c.markClosedOnDrop()
			return false
		}

		timer := time.NewTimer(delay)
		select {
		case <-c.closeCh:
			timer.Stop()
			return false
		case <-timer.C:
		}

		conn, err := dialWS(dialCtx, c.wsURL, dialOptions{
			origin:        c.cfg.origin,
			maxFrameBytes: c.cfg.maxMessageBytes + 64*1024,
		})
		if err != nil {
			delay *= 2
			if delay > c.cfg.maxBackoff {
				delay = c.cfg.maxBackoff
			}
			continue
		}

		c.mu.Lock()
		if c.closed {
			ready := c.connReadyCh
			c.reconnecting = false
			c.connReadyCh = nil
			c.mu.Unlock()
			_ = conn.Close()
			if ready != nil {
				close(ready)
			}
			return false
		}
		c.conn = conn
		c.reconnecting = false
		ready := c.connReadyCh
		c.connReadyCh = nil
		c.mu.Unlock()
		if ready != nil {
			close(ready)
		}
		return true
	}
}

func (c *Client) markClosedOnDrop() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		c.conn = nil
		if c.reconnecting && c.connReadyCh != nil {
			close(c.connReadyCh)
			c.connReadyCh = nil
		}
		close(c.closeCh)
	}
	c.mu.Unlock()
}

func (c *Client) isClosed() bool {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	return closed
}

func (c *Client) failAllStreams(termErr *Status) {
	c.mu.Lock()
	active := make([]*clientStream, 0, len(c.streams))
	for id, cs := range c.streams {
		active = append(active, cs)
		delete(c.streams, id)
	}
	c.mu.Unlock()

	for _, cs := range active {
		cs.failTransport(termErr)
	}
}

func (c *Client) dispatchFrame(f Frame) {
	switch f.Type {
	case FramePing:
		_ = c.sendFrame(Frame{StreamID: f.StreamID, Type: FramePong, Payload: f.Payload})
		return
	case FramePong:
		return
	}

	c.mu.Lock()
	cs := c.streams[f.StreamID]
	c.mu.Unlock()
	if cs == nil {
		return
	}

	switch f.Type {
	case FrameData:
		cs.enqueueData(f.Payload)
	case FrameTrailers:
		tp, err := DecodeTrailersPayload(f.Payload)
		if err != nil {
			tp = TrailersPayload{Code: Internal, Message: err.Error()}
		}
		c.removeStream(f.StreamID)
		cs.finishRemote(tp)
	case FrameReset:
		code := DecodeResetPayload(f.Payload)
		c.removeStream(f.StreamID)
		cs.finishReset(code)
	}
}

func (c *Client) removeStream(streamID uint32) {
	c.mu.Lock()
	delete(c.streams, streamID)
	c.mu.Unlock()
}

func (c *Client) sendFrame(f Frame) error {
	raw, err := EncodeFrame(f)
	if err != nil {
		return err
	}
	c.mu.Lock()
	conn := c.conn
	closed := c.closed
	c.mu.Unlock()
	if closed || conn == nil {
		return NewStatus(Unavailable, "grpcws: connection closed")
	}

	c.sendMu.Lock()
	err = conn.Send(raw)
	c.sendMu.Unlock()
	if err != nil {
		return NewStatus(Unavailable, "grpcws: send failed: "+err.Error())
	}
	return nil
}

func (c *Client) waitConn(ctx context.Context) error {
	for {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return NewStatus(Unavailable, "grpcws: client is closed")
		}
		if c.conn != nil {
			c.mu.Unlock()
			return nil
		}
		readyCh := c.connReadyCh
		c.mu.Unlock()

		if readyCh == nil {
			return NewStatus(Unavailable, "grpcws: connection unavailable")
		}
		select {
		case <-ctx.Done():
			st, _ := FromError(ctx.Err())
			return st
		case <-c.closeCh:
			return NewStatus(Unavailable, "grpcws: client is closed")
		case <-readyCh:
		}
	}
}

func (c *Client) openStream(ctx context.Context, fullMethod string) (*clientStream, error) {
	if c == nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: nil client", nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		st, _ := FromError(err)
		return nil, st
	}
	if !isValidFullMethod(fullMethod) {
		return nil, NewStatus(InvalidArgument, "invalid gRPC method name: "+fullMethod)
	}
	if err := c.waitConn(ctx); err != nil {
		return nil, err
	}

	var deadlineMs int64
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl).Milliseconds()
		if rem <= 0 {
			return nil, NewStatus(DeadlineExceeded, "context deadline exceeded")
		}
		deadlineMs = rem
	}
	outMD, _ := OutgoingMetadata(ctx)
	openBytes, err := EncodeOpenPayload(OpenPayload{
		Method:     fullMethod,
		DeadlineMs: deadlineMs,
		Metadata:   outMD,
	})
	if err != nil {
		return nil, err
	}

	cs := &clientStream{
		client:   c,
		ctx:      ctx,
		notifyCh: make(chan struct{}, 1),
	}

	c.mu.Lock()
	if c.closed || c.conn == nil {
		c.mu.Unlock()
		return nil, NewStatus(Unavailable, "grpcws: client is closed")
	}
	var id uint32
	const maxIDAttempts = 64
	for attempt := 0; attempt < maxIDAttempts; attempt++ {
		cand := c.nextStreamID.Add(1)
		if cand == 0 {
			continue
		}
		if _, exists := c.streams[cand]; !exists {
			id = cand
			break
		}
	}
	if id == 0 {
		c.mu.Unlock()
		return nil, NewStatus(ResourceExhausted, "grpcws: no available stream IDs")
	}
	cs.id = id
	c.streams[id] = cs
	c.mu.Unlock()

	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, cs.cancelByContext)
		cs.mu.Lock()
		if cs.remoteDone || cs.localClosed {
			cs.mu.Unlock()
			stop()
		} else {
			cs.stopWatch = stop
			cs.mu.Unlock()
		}
	}

	if err := c.sendFrame(Frame{StreamID: id, Type: FrameOpen, Payload: openBytes}); err != nil {
		c.removeStream(id)
		cs.failTransport(NewStatus(Unavailable, err.Error()))
		return nil, err
	}
	return cs, nil
}

type clientStream struct {
	id     uint32
	client *Client
	ctx    context.Context

	mu          sync.Mutex
	queue       [][]byte
	remoteDone  bool
	localClosed bool
	trailers    Metadata
	termErr     error
	ctxErr      error

	notifyCh  chan struct{}
	finished  atomic.Bool
	stopWatch func() bool
}

func (s *clientStream) notify() {
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

func (s *clientStream) enqueueData(payload []byte) {
	s.mu.Lock()
	if !s.remoteDone && !s.localClosed {
		s.queue = append(s.queue, payload)
	}
	s.mu.Unlock()
	s.notify()
}

func (s *clientStream) finishRemote(tp TrailersPayload) {
	s.finished.Store(true)

	s.mu.Lock()
	stop := s.stopWatch
	s.stopWatch = nil
	if !s.remoteDone {
		s.remoteDone = true
		s.trailers = tp.Trailers
		if tp.Code != OK {
			s.termErr = &Status{
				Code:     tp.Code,
				Message:  tp.Message,
				Trailers: tp.Trailers,
			}
		}
	}
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	s.notify()
}

func (s *clientStream) finishReset(code Code) {
	s.finished.Store(true)

	s.mu.Lock()
	stop := s.stopWatch
	s.stopWatch = nil
	if !s.remoteDone {
		s.remoteDone = true
		if s.termErr == nil {
			s.termErr = NewStatus(code, "stream reset by server")
		}
	}
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	s.notify()
}

func (s *clientStream) failTransport(st *Status) {
	s.finished.Store(true)

	s.mu.Lock()
	stop := s.stopWatch
	s.stopWatch = nil
	if !s.remoteDone {
		s.remoteDone = true
		if s.termErr == nil {
			s.termErr = st
		}
	}
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	s.notify()
}

func (s *clientStream) cancelByContext() {
	code := Canceled
	if errors.Is(s.ctx.Err(), context.DeadlineExceeded) {
		code = DeadlineExceeded
	}
	st, _ := FromError(s.ctx.Err())

	s.mu.Lock()
	s.stopWatch = nil
	if !s.remoteDone {
		s.ctxErr = st
		s.remoteDone = true
		s.termErr = st
	}
	s.mu.Unlock()
	s.notify()

	s.client.removeStream(s.id)
	if s.finished.CompareAndSwap(false, true) {
		_ = s.client.sendFrame(Frame{
			StreamID: s.id,
			Type:     FrameReset,
			Payload:  EncodeResetPayload(code),
		})
	}
}

func (s *clientStream) closeLocal() error {
	s.mu.Lock()
	stop := s.stopWatch
	s.stopWatch = nil
	if s.localClosed {
		s.mu.Unlock()
		if stop != nil {
			stop()
		}
		return nil
	}
	s.localClosed = true
	if !s.remoteDone {
		s.remoteDone = true
		if s.termErr == nil {
			s.termErr = NewStatus(Canceled, "stream closed by caller")
		}
	}
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	s.notify()

	s.client.removeStream(s.id)
	if s.finished.CompareAndSwap(false, true) {
		return s.client.sendFrame(Frame{
			StreamID: s.id,
			Type:     FrameReset,
			Payload:  EncodeResetPayload(Canceled),
		})
	}
	return nil
}

func (s *clientStream) sendRaw(msg []byte) error {
	if err := s.ctx.Err(); err != nil {
		st, _ := FromError(err)
		return st
	}
	s.mu.Lock()
	closed := s.localClosed || s.remoteDone
	termErr := s.termErr
	s.mu.Unlock()
	if closed {
		if termErr != nil {
			return termErr
		}
		return NewStatus(Canceled, "stream closed")
	}

	lpm, err := EncodeLPM(msg, s.client.cfg.compress)
	if err != nil {
		return err
	}
	if len(lpm)-lpmHeaderSize > s.client.cfg.maxMessageBytes {
		return errcode.New(errcode.RPCTooLarge, "grpcws: outbound message exceeds max bytes", nil)
	}
	return s.client.sendFrame(Frame{
		StreamID: s.id,
		Type:     FrameData,
		Payload:  lpm,
	})
}

func (s *clientStream) halfClose() error {
	if err := s.ctx.Err(); err != nil {
		st, _ := FromError(err)
		return st
	}
	return s.client.sendFrame(Frame{
		StreamID: s.id,
		Type:     FrameHalfClose,
	})
}

func (s *clientStream) recvRaw() ([]byte, error) {
	for {
		s.mu.Lock()
		if len(s.queue) > 0 {
			raw := s.queue[0]
			s.queue[0] = nil
			s.queue = s.queue[1:]
			s.mu.Unlock()

			payload, _, _, err := DecodeLPM(raw, s.client.cfg.maxMessageBytes)
			if err != nil {
				_ = s.closeLocal()
				return nil, err
			}
			return payload, nil
		}
		if s.ctxErr != nil {
			err := s.ctxErr
			s.mu.Unlock()
			return nil, err
		}
		if s.localClosed {
			err := s.termErr
			s.mu.Unlock()
			if err == nil {
				err = NewStatus(Canceled, "stream closed")
			}
			return nil, err
		}
		if s.remoteDone {
			err := s.termErr
			s.mu.Unlock()
			if err == nil {
				return nil, io.EOF
			}
			return nil, err
		}
		s.mu.Unlock()

		select {
		case <-s.notifyCh:
		case <-s.ctx.Done():
			st, _ := FromError(s.ctx.Err())
			return nil, st
		}
	}
}

func (s *clientStream) trailerSnapshot() Metadata {
	s.mu.Lock()
	t := s.trailers.Clone()
	s.mu.Unlock()
	return t
}

// Unary invokes a unary RPC over c and waits for a single response and terminal status.
func Unary[Req, Resp any](
	ctx context.Context,
	c *Client,
	fullMethod string,
	req Req,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
) (Resp, error) {
	var zero Resp
	if reqCodec == nil || respCodec == nil {
		return zero, errcode.New(errcode.RPCBadRequest, "grpcws: nil codec", nil)
	}
	rawReq, err := reqCodec.Marshal(req)
	if err != nil {
		return zero, err
	}
	cs, err := c.openStream(ctx, fullMethod)
	if err != nil {
		return zero, err
	}
	if err := cs.sendRaw(rawReq); err != nil {
		_ = cs.closeLocal()
		return zero, err
	}
	if err := cs.halfClose(); err != nil {
		_ = cs.closeLocal()
		return zero, err
	}

	rawResp, err := cs.recvRaw()
	if err != nil {
		_ = cs.closeLocal()
		if errors.Is(err, io.EOF) {
			return zero, NewStatus(Internal, "unary RPC completed without response message")
		}
		return zero, err
	}
	// Wait for terminal trailers status after receiving the single response payload.
	if extra, tailErr := cs.recvRaw(); tailErr != nil && !errors.Is(tailErr, io.EOF) {
		_ = cs.closeLocal()
		return zero, tailErr
	} else if tailErr == nil && extra != nil {
		_ = cs.closeLocal()
		return zero, NewStatus(Internal, "unary RPC received multiple response messages")
	}

	resp, err := respCodec.Unmarshal(rawResp)
	if err != nil {
		return zero, err
	}
	return resp, nil
}

// ServerStream receives messages from a server-streaming RPC.
type ServerStream[Resp any] struct {
	cs    *clientStream
	codec Codec[Resp]
}

// OpenServerStream starts a server-streaming RPC by sending the initial request.
func OpenServerStream[Req, Resp any](
	ctx context.Context,
	c *Client,
	fullMethod string,
	req Req,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
) (*ServerStream[Resp], error) {
	if reqCodec == nil || respCodec == nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: nil codec", nil)
	}
	rawReq, err := reqCodec.Marshal(req)
	if err != nil {
		return nil, err
	}
	cs, err := c.openStream(ctx, fullMethod)
	if err != nil {
		return nil, err
	}
	if err := cs.sendRaw(rawReq); err != nil {
		_ = cs.closeLocal()
		return nil, err
	}
	if err := cs.halfClose(); err != nil {
		_ = cs.closeLocal()
		return nil, err
	}
	return &ServerStream[Resp]{cs: cs, codec: respCodec}, nil
}

// Recv reads the next message from the server stream, returning io.EOF on clean completion.
func (s *ServerStream[Resp]) Recv() (Resp, error) {
	var zero Resp
	raw, err := s.cs.recvRaw()
	if err != nil {
		return zero, err
	}
	return s.codec.Unmarshal(raw)
}

// Trailer returns trailing metadata received after the stream terminates.
func (s *ServerStream[Resp]) Trailer() Metadata {
	return s.cs.trailerSnapshot()
}

// Close cancels and releases the stream if not already terminated.
func (s *ServerStream[Resp]) Close() error {
	return s.cs.closeLocal()
}

// ClientStream sends messages to a client-streaming RPC and receives one response.
type ClientStream[Req, Resp any] struct {
	cs        *clientStream
	reqCodec  Codec[Req]
	respCodec Codec[Resp]
}

// OpenClientStream starts a client-streaming RPC.
func OpenClientStream[Req, Resp any](
	ctx context.Context,
	c *Client,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
) (*ClientStream[Req, Resp], error) {
	if reqCodec == nil || respCodec == nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: nil codec", nil)
	}
	cs, err := c.openStream(ctx, fullMethod)
	if err != nil {
		return nil, err
	}
	return &ClientStream[Req, Resp]{
		cs:        cs,
		reqCodec:  reqCodec,
		respCodec: respCodec,
	}, nil
}

// Send encodes and transmits one request message on the stream.
func (s *ClientStream[Req, Resp]) Send(req Req) error {
	raw, err := s.reqCodec.Marshal(req)
	if err != nil {
		return err
	}
	return s.cs.sendRaw(raw)
}

// CloseAndRecv signals half-close and awaits the single server response and status.
func (s *ClientStream[Req, Resp]) CloseAndRecv() (Resp, error) {
	var zero Resp
	if err := s.cs.halfClose(); err != nil {
		_ = s.cs.closeLocal()
		return zero, err
	}
	rawResp, err := s.cs.recvRaw()
	if err != nil {
		_ = s.cs.closeLocal()
		if errors.Is(err, io.EOF) {
			return zero, NewStatus(Internal, "client stream completed without response message")
		}
		return zero, err
	}
	if extra, tailErr := s.cs.recvRaw(); tailErr != nil && !errors.Is(tailErr, io.EOF) {
		_ = s.cs.closeLocal()
		return zero, tailErr
	} else if tailErr == nil && extra != nil {
		_ = s.cs.closeLocal()
		return zero, NewStatus(Internal, "client stream received multiple response messages")
	}
	return s.respCodec.Unmarshal(rawResp)
}

// Trailer returns trailing metadata received after the stream terminates.
func (s *ClientStream[Req, Resp]) Trailer() Metadata {
	return s.cs.trailerSnapshot()
}

// Close cancels and releases the stream.
func (s *ClientStream[Req, Resp]) Close() error {
	return s.cs.closeLocal()
}

// BidiStream supports full-duplex concurrent Send and Recv over one multiplexed stream.
type BidiStream[Req, Resp any] struct {
	cs        *clientStream
	reqCodec  Codec[Req]
	respCodec Codec[Resp]
}

// OpenBidiStream opens a bidirectional streaming RPC.
func OpenBidiStream[Req, Resp any](
	ctx context.Context,
	c *Client,
	fullMethod string,
	reqCodec Codec[Req],
	respCodec Codec[Resp],
) (*BidiStream[Req, Resp], error) {
	if reqCodec == nil || respCodec == nil {
		return nil, errcode.New(errcode.RPCBadRequest, "grpcws: nil codec", nil)
	}
	cs, err := c.openStream(ctx, fullMethod)
	if err != nil {
		return nil, err
	}
	return &BidiStream[Req, Resp]{
		cs:        cs,
		reqCodec:  reqCodec,
		respCodec: respCodec,
	}, nil
}

// Send encodes and sends a request message to the server.
func (s *BidiStream[Req, Resp]) Send(req Req) error {
	raw, err := s.reqCodec.Marshal(req)
	if err != nil {
		return err
	}
	return s.cs.sendRaw(raw)
}

// CloseSend half-closes the client send direction while keeping Recv open.
func (s *BidiStream[Req, Resp]) CloseSend() error {
	return s.cs.halfClose()
}

// Recv receives the next response message from the server, returning io.EOF on completion.
func (s *BidiStream[Req, Resp]) Recv() (Resp, error) {
	var zero Resp
	raw, err := s.cs.recvRaw()
	if err != nil {
		return zero, err
	}
	return s.respCodec.Unmarshal(raw)
}

// Trailer returns trailing metadata received after the stream terminates.
func (s *BidiStream[Req, Resp]) Trailer() Metadata {
	return s.cs.trailerSnapshot()
}

// Close cancels and releases the bidirectional stream.
func (s *BidiStream[Req, Resp]) Close() error {
	return s.cs.closeLocal()
}
