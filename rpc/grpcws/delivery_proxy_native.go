//go:build !js || !wasm

package grpcws

// checkDelivery is the UpstreamProxy counterpart of serverStream.checkDelivery.
// It returns nil when the next message may move. On denial the call ends with
// PermissionDenied: the queue is dropped, its credits are released and the
// upstream request is canceled. A canceled stream reports its own cancellation
// instead. The check context carries the call's OPEN metadata. The proxy has no
// registered handler, so StreamInfo holds only the method name.
func (s *proxyStream) checkDelivery() error {
	if st := s.getAbortErr(); st != nil {
		return st
	}
	if s.delivery == nil || s.delivery.allow(WithIncomingMetadata(s.ctx, s.md)) {
		return nil
	}
	if err := s.ctx.Err(); err != nil {
		st, _ := FromError(err)
		return st
	}
	st := NewStatus(PermissionDenied, "stream delivery denied")
	s.mu.Lock()
	if s.abortErr == nil {
		s.abortErr = st
	}
	if s.termErr == nil {
		s.termErr = st
	}
	s.closed = true
	s.mu.Unlock()
	s.releaseQueue()
	s.cancel()
	if s.onDeliveryDenied != nil {
		s.onDeliveryDenied()
	}
	s.notify()
	return st
}
