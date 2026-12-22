//go:build !js || !wasm

package grpcws

import (
	"context"
	"fmt"
	"net/http"
	"sync"
)

// ServeHTTP upgrades an incoming WebSocket request to grpc-ws.v1 and serves
// multiplexed RPC streams until the connection closes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.drain.isDraining() {
		http.Error(w, "server draining", http.StatusServiceUnavailable)
		return
	}
	ws, err := acceptWebSocketPeer(w, r, s.cfg.allowedOrigins, s.cfg.requireOrigin, s.cfg.resolvedPeer, s.cfg.maxMessageBytes+64*1024)
	if err != nil {
		return
	}
	dc, ok := s.drain.admit(ws)
	if !ok {
		_ = ws.Close()
		return
	}
	defer s.drain.release(dc)
	defer func() { _ = ws.Close() }()

	connCtx, connCancel := context.WithCancel(r.Context())
	defer connCancel()
	retire := retireOnDenial(s.cfg.closeOnDeliveryDenial, connCancel, ws)

	var (
		writeMu   sync.Mutex
		streamsMu sync.Mutex
		streams   = make(map[uint32]*serverStream)
		wg        sync.WaitGroup
	)
	socketBudget := NewQueueBudget(s.cfg.maxSocketQueueBytes)

	sendFrame := func(f Frame) error {
		raw, err := EncodeFrame(f)
		if err != nil {
			return err
		}
		writeMu.Lock()
		err = ws.Send(raw)
		writeMu.Unlock()
		return err
	}

	defer func() {
		connCancel()
		streamsMu.Lock()
		for _, ss := range streams {
			ss.cancelAndFail(NewStatus(Canceled, "connection closed"))
		}
		streamsMu.Unlock()
		wg.Wait()
	}()

	for {
		raw, err := ws.Recv()
		if err != nil {
			return
		}
		frame, err := DecodeFrame(raw, s.cfg.maxMessageBytes+64*1024)
		if err != nil {
			closeWS(ws, 1002, "invalid tunnel frame")
			return
		}

		switch frame.Type {
		case FramePing:
			_ = sendFrame(Frame{StreamID: frame.StreamID, Type: FramePong, Payload: frame.Payload})

		case FramePong:
			// Keepalive pong received.

		case FrameOpen:
			if frame.StreamID == 0 {
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    InvalidArgument,
					Message: "invalid stream id",
				})
				continue
			}
			open, err := DecodeOpenPayload(frame.Payload)
			if err != nil || !isValidFullMethod(open.Method) {
				msg := "invalid gRPC method name"
				if err != nil {
					msg = "invalid open payload"
				}
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    InvalidArgument,
					Message: msg,
				})
				continue
			}

			if tp, retired := s.cfg.retireTrailers(connCtx, open); retired {
				_ = sendTrailersFrame(sendFrame, frame.StreamID, tp)
				continue
			}

			s.mu.RLock()
			mh := s.handlers[open.Method]
			interceptors := make([]Interceptor, len(s.interceptors))
			copy(interceptors, s.interceptors)
			s.mu.RUnlock()

			if mh == nil {
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    Unimplemented,
					Message: "unimplemented method: " + open.Method,
				})
				continue
			}

			streamCtx := connCtx
			var cancel context.CancelFunc
			if open.DeadlineMs > 0 {
				streamCtx, cancel = context.WithTimeout(streamCtx, clampTimeoutMs(open.DeadlineMs))
			} else {
				streamCtx, cancel = context.WithCancel(streamCtx)
			}
			if len(open.Metadata) > 0 {
				streamCtx = WithIncomingMetadata(streamCtx, open.Metadata)
			}
			streamCtx, trailerH := withTrailerHolder(streamCtx)

			ss := &serverStream{
				id:               frame.StreamID,
				ctx:              streamCtx,
				cancel:           cancel,
				trailers:         trailerH,
				maxMessageBytes:  s.cfg.maxMessageBytes,
				maxQueueBytes:    s.cfg.maxStreamQueueBytes,
				budget:           s.cfg.queueBudget,
				socketBudget:     socketBudget,
				allowMultiple:    mh.info.IsClientStream,
				delivery:         s.cfg.delivery.guard(mh.info),
				onDeliveryDenied: retire,
				compress:         s.cfg.compress,
				sendFrame:        sendFrame,
				notifyCh:         make(chan struct{}, 1),
			}

			streamsMu.Lock()
			if _, dup := streams[frame.StreamID]; dup {
				streamsMu.Unlock()
				cancel()
				_ = sendFrame(Frame{
					StreamID: frame.StreamID,
					Type:     FrameReset,
					Payload:  EncodeResetPayload(InvalidArgument),
				})
				continue
			}
			if s.cfg.maxConcurrentStreams > 0 && len(streams) >= s.cfg.maxConcurrentStreams {
				streamsMu.Unlock()
				cancel()
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    ResourceExhausted,
					Message: "max concurrent streams exceeded",
				})
				continue
			}
			if !s.drain.beginStream(dc) {
				streamsMu.Unlock()
				cancel()
				_ = sendTrailersFrame(sendFrame, frame.StreamID, TrailersPayload{
					Code:    Unavailable,
					Message: "server draining",
				})
				continue
			}
			streams[frame.StreamID] = ss
			streamsMu.Unlock()

			wg.Add(1)
			go func(id uint32, entry *methodEntry, st *serverStream, ics []Interceptor) {
				defer wg.Done()
				defer s.drain.endStream(dc)
				defer st.cancel()
				// Messages the handler never read (a rejected or abandoned stream) still
				// hold shared QueueBudget bytes; return them when the stream ends.
				defer st.releaseQueue()
				defer func() {
					streamsMu.Lock()
					delete(streams, id)
					streamsMu.Unlock()
				}()
				defer func() {
					if rec := recover(); rec != nil {
						if s.cfg.errorLogger != nil {
							s.cfg.errorLogger(entry.info.FullMethod, fmt.Errorf("panic recovered: %v", rec))
						}
						if !st.resetByPeer.Load() {
							_ = sendTrailersFrame(sendFrame, id, TrailersPayload{
								Code:     Internal,
								Message:  "internal server error",
								Trailers: st.trailers.snapshot(),
							})
						}
					}
				}()

				exec := Handler(func(execCtx context.Context) error {
					return entry.run(execCtx, st)
				})
				for i := len(ics) - 1; i >= 0; i-- {
					ic := ics[i]
					next := exec
					info := entry.info
					exec = func(execCtx context.Context) error {
						return ic(execCtx, &info, next)
					}
				}

				runErr := exec(st.ctx)
				if st.resetByPeer.Load() {
					return
				}

				tp := TrailersPayload{
					Code:     OK,
					Trailers: st.trailers.snapshot(),
				}
				if abortErr := st.getAbortErr(); abortErr != nil {
					tp.Code = abortErr.Code
					tp.Message = abortErr.Message
				} else if runErr != nil {
					status, isStatus := FromError(runErr)
					if isStatus {
						tp.Code = status.Code
						tp.Message = status.Message
						tp.Trailers = mergeMetadata(tp.Trailers, status.Trailers)
					} else {
						if s.cfg.errorLogger != nil {
							s.cfg.errorLogger(entry.info.FullMethod, runErr)
						}
						code := status.Code
						if code == Unknown || code == OK {
							code = Internal
						}
						tp.Code = code
						tp.Message = sanitizedStatusMessage(code)
					}
				}
				_ = sendTrailersFrame(sendFrame, id, tp)
			}(frame.StreamID, mh, ss, interceptors)

		case FrameData:
			streamsMu.Lock()
			ss := streams[frame.StreamID]
			streamsMu.Unlock()
			if ss != nil {
				ss.enqueueData(frame.Payload)
			}

		case FrameHalfClose:
			streamsMu.Lock()
			ss := streams[frame.StreamID]
			streamsMu.Unlock()
			if ss != nil {
				ss.markHalfClosed()
			}

		case FrameReset:
			streamsMu.Lock()
			ss := streams[frame.StreamID]
			streamsMu.Unlock()
			if ss != nil {
				code := DecodeResetPayload(frame.Payload)
				ss.resetByPeer.Store(true)
				ss.cancelAndFail(NewStatus(code, "stream reset by client"))
			}
		}
	}
}

func sendTrailersFrame(sendFn func(Frame) error, streamID uint32, tp TrailersPayload) error {
	payload, err := EncodeTrailersPayload(tp)
	if err != nil {
		return err
	}
	return sendFn(Frame{
		StreamID: streamID,
		Type:     FrameTrailers,
		Payload:  payload,
	})
}
