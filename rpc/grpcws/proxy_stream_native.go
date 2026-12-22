//go:build !js || !wasm

package grpcws

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
)

type proxyStream struct {
	id            uint32
	ctx           context.Context
	cancel        context.CancelFunc
	maxQueueBytes int
	socketLimit   int
	budget        *QueueBudget
	socketBudget  *QueueBudget
	resetByPeer   atomic.Bool

	mu          sync.Mutex
	chunks      [][]byte
	cur         []byte
	queuedBytes int
	halfClosed  bool
	closed      bool
	termErr     error
	abortErr    *Status
	notifyCh    chan struct{}
	delivery    *deliveryGuard
	md          Metadata
	// onDeliveryDenied is nil unless the proxy retires its socket on denial.
	onDeliveryDenied func()
}

func (s *proxyStream) notify() {
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

func (s *proxyStream) getAbortErr() *Status {
	s.mu.Lock()
	err := s.abortErr
	s.mu.Unlock()
	return err
}

func (s *proxyStream) enqueue(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	s.mu.Lock()
	if s.halfClosed || s.closed || s.termErr != nil {
		s.mu.Unlock()
		return
	}
	if (s.maxQueueBytes > 0 && s.queuedBytes+len(chunk) > s.maxQueueBytes) || !reserveBudgets(len(chunk), s.socketBudget, s.budget) {
		st := NewStatus(ResourceExhausted, "stream receive queue exceeded limit")
		s.termErr = st
		s.abortErr = st
		s.closed = true
		s.mu.Unlock()
		s.cancel()
		s.notify()
		return
	}
	s.queuedBytes += len(chunk)
	s.chunks = append(s.chunks, chunk)
	s.mu.Unlock()
	s.notify()
}

func (s *proxyStream) markHalfClosed() {
	s.mu.Lock()
	s.halfClosed = true
	s.mu.Unlock()
	s.notify()
}

func (s *proxyStream) cancelAndClose(err error) {
	s.releaseQueue()
	s.mu.Lock()
	if s.termErr == nil {
		s.termErr = err
	}
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	s.notify()
}

func (s *proxyStream) releaseQueue() {
	s.mu.Lock()
	n := s.queuedBytes
	s.chunks = nil
	s.cur = nil
	s.queuedBytes = 0
	s.mu.Unlock()
	releaseBudgets(n, s.socketBudget, s.budget)
}

func (s *proxyStream) Read(p []byte) (int, error) {
	for {
		s.mu.Lock()
		pending := len(s.cur) == 0 && len(s.chunks) > 0
		s.mu.Unlock()
		if pending {
			if err := s.checkDelivery(); err != nil {
				return 0, err
			}
		}
		s.mu.Lock()
		if len(s.cur) == 0 && len(s.chunks) > 0 {
			s.cur = s.chunks[0]
			s.chunks[0] = nil
			s.chunks = s.chunks[1:]
		}
		if len(s.cur) > 0 {
			n := copy(p, s.cur)
			s.cur = s.cur[n:]
			s.queuedBytes -= n
			releaseBudgets(n, s.socketBudget, s.budget)
			s.mu.Unlock()
			return n, nil
		}
		if s.termErr != nil {
			err := s.termErr
			s.mu.Unlock()
			return 0, err
		}
		if s.closed {
			s.mu.Unlock()
			return 0, io.ErrClosedPipe
		}
		if s.halfClosed {
			s.mu.Unlock()
			return 0, io.EOF
		}
		s.mu.Unlock()

		select {
		case <-s.notifyCh:
		case <-s.ctx.Done():
			return 0, s.ctx.Err()
		}
	}
}

func (s *proxyStream) Close() error {
	// A rejected stream keeps its retained chunks until now; return them so a
	// shared QueueBudget does not shrink for the life of the application.
	s.releaseQueue()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.notify()
	return nil
}
