package grpcws

import (
	"context"
	"sync"
	"time"
)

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

			if !c.cfg.reconnect || c.isClosed() || c.retiredErr() != nil {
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
			origin:          c.cfg.origin,
			maxFrameBytes:   c.cfg.maxMessageBytes + 64*1024,
			extendedConnect: c.cfg.extendedConnect,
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
