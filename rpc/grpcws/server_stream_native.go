//go:build !js || !wasm

package grpcws

import (
	"context"
	"io"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

type serverStream struct {
	id               uint32
	ctx              context.Context
	cancel           context.CancelFunc
	trailers         *trailerHolder
	maxMessageBytes  int
	maxQueueBytes    int
	socketLimit      int
	budget           *QueueBudget
	socketBudget     *QueueBudget
	allowMultiple    bool
	delivery         *deliveryGuard
	onDeliveryDenied func()
	compress         bool
	sendFrame        func(Frame) error
	resetByPeer      atomic.Bool

	mu            sync.Mutex
	queue         [][]byte
	queuedBytes   int
	enqueuedCount int
	halfClosed    bool
	termErr       error
	abortErr      *Status
	notifyCh      chan struct{}
}

func (s *serverStream) notify() {
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

func (s *serverStream) getAbortErr() *Status {
	s.mu.Lock()
	err := s.abortErr
	s.mu.Unlock()
	return err
}

func (s *serverStream) enqueueData(payload []byte) {
	s.mu.Lock()
	if s.halfClosed || s.termErr != nil {
		s.mu.Unlock()
		return
	}
	if !s.allowMultiple && s.enqueuedCount >= 1 {
		st := NewStatus(InvalidArgument, "unexpected extra request message")
		s.termErr = st
		s.abortErr = st
		s.mu.Unlock()
		s.cancel()
		s.notify()
		return
	}
	if (s.maxQueueBytes > 0 && s.queuedBytes+len(payload) > s.maxQueueBytes) || !reserveBudgets(len(payload), s.socketBudget, s.budget) {
		st := NewStatus(ResourceExhausted, "stream receive queue exceeded limit")
		s.termErr = st
		s.abortErr = st
		s.mu.Unlock()
		s.cancel()
		s.notify()
		return
	}
	s.enqueuedCount++
	s.queuedBytes += len(payload)
	s.queue = append(s.queue, payload)
	s.mu.Unlock()
	s.notify()
}

func (s *serverStream) markHalfClosed() {
	s.mu.Lock()
	s.halfClosed = true
	s.mu.Unlock()
	s.notify()
}

func (s *serverStream) cancelAndFail(err error) {
	s.releaseQueue()
	s.mu.Lock()
	if s.termErr == nil {
		s.termErr = err
	}
	s.mu.Unlock()
	s.cancel()
	s.notify()
}

func (s *serverStream) releaseQueue() {
	s.mu.Lock()
	n := s.queuedBytes
	s.queue = nil
	s.queuedBytes = 0
	s.mu.Unlock()
	releaseBudgets(n, s.socketBudget, s.budget)
}

func (s *serverStream) recvRaw() ([]byte, error) {
	for {
		s.mu.Lock()
		pending := len(s.queue) > 0
		s.mu.Unlock()
		if pending {
			if err := s.checkDelivery(); err != nil {
				return nil, err
			}
		}
		s.mu.Lock()
		if len(s.queue) > 0 {
			raw := s.queue[0]
			s.queue[0] = nil
			s.queue = s.queue[1:]
			s.queuedBytes -= len(raw)
			releaseBudgets(len(raw), s.socketBudget, s.budget)
			s.mu.Unlock()

			payload, _, _, err := DecodeLPM(raw, s.maxMessageBytes)
			if err != nil {
				return nil, err
			}
			return payload, nil
		}
		if s.termErr != nil {
			err := s.termErr
			s.mu.Unlock()
			return nil, err
		}
		if s.halfClosed {
			s.mu.Unlock()
			return nil, io.EOF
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

func (s *serverStream) sendRaw(msg []byte) error {
	if err := s.ctx.Err(); err != nil {
		st, _ := FromError(err)
		return st
	}
	if err := s.checkDelivery(); err != nil {
		return err
	}
	lpm, err := EncodeLPM(msg, s.compress)
	if err != nil {
		return err
	}
	if len(lpm)-lpmHeaderSize > s.maxMessageBytes {
		return errcode.New(errcode.RPCTooLarge, "grpcws: outbound message exceeds max bytes", nil)
	}
	return s.sendFrame(Frame{
		StreamID: s.id,
		Type:     FrameData,
		Payload:  lpm,
	})
}
