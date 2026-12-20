package grpcws

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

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
	trailersIn  bool // the server ended the stream with a trailers frame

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
	var rr *ReloadRequiredError

	s.mu.Lock()
	stop := s.stopWatch
	s.stopWatch = nil
	if !s.remoteDone {
		s.remoteDone = true
		s.trailersIn = true
		s.trailers = tp.Trailers
		if tp.Code != OK {
			if rr = reloadRequiredFrom(tp, s.client.buildVersion()); rr != nil {
				s.termErr = rr
			} else {
				s.termErr = &Status{
					Code:     tp.Code,
					Message:  tp.Message,
					Trailers: tp.Trailers,
				}
			}
		}
	}
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	if rr != nil {
		s.client.noteReloadRequired(s, rr)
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

// sendRequest sends the single request message and half-closes the stream.
// A server may answer, and even finish, before it has read the request. The
// messages and status it sent are already queued and Recv delivers them in
// order, so a stream the server ended with trailers is not a send failure.
// Failing here would surface the terminal status ahead of queued messages.
func (s *clientStream) sendRequest(msg []byte) error {
	if err := s.sendRaw(msg); err != nil {
		if s.endedByServer() {
			return nil
		}
		return err
	}
	if err := s.halfClose(); err != nil && !s.endedByServer() {
		return err
	}
	return nil
}

// endedByServer reports whether the server finished the stream with trailers
// and the caller has not closed it.
func (s *clientStream) endedByServer() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trailersIn && !s.localClosed && s.ctxErr == nil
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
