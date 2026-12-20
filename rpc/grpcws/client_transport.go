package grpcws

import (
	"context"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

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
	if e := c.retiredErr(); e != nil {
		return nil, e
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
	if build := c.buildVersion(); build != "" {
		outMD = outMD.Clone()
		if outMD == nil {
			outMD = make(Metadata)
		}
		outMD.Set(MetadataFWBuild, build)
	}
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
