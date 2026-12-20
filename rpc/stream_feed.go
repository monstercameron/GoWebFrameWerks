package rpc

import "context"

// StreamFeed is the delivery side of one subscription whose frames come from a
// TransportFunc instead of the network. SubscribeWith hands a *StreamFeed to
// the context's TransportFunc as outPtr when the procedure is a KindStream, so
// a test double drives the subscription through the same decode, callback and
// terminal-outcome path as a real server. A StreamFeed is not safe for
// concurrent use; callers serialize their calls.
type StreamFeed struct {
	ctx   context.Context
	codec Codec
	st    *streamState
	onMsg func([]byte)
	onErr func(error)
}

// Context returns the subscription's context, which ends when it is canceled
// or finished.
func (f *StreamFeed) Context() context.Context { return f.ctx }

// Message delivers one data frame. raw is decoded by the procedure's codec, as
// an event of a real stream would be. It is dropped after the subscription
// finished.
func (f *StreamFeed) Message(raw []byte) {
	if f.onMsg != nil {
		f.onMsg(raw)
	}
}

// Error delivers an error event and records it, so a later End finishes the
// subscription as StreamFailed, as an error event followed by the end event
// does on the wire.
func (f *StreamFeed) Error(err error) {
	f.st.setRemote(err)
	if f.onErr != nil {
		f.onErr(err)
	}
}

// End delivers the end event: StreamCompleted, or StreamFailed after Error.
func (f *StreamFeed) End() { f.st.finish(f.ctx, StreamCompleted, nil) }

// Fail ends the subscription as StreamFailed with err, as a failed response or
// request does. It reports err through the error callback first.
func (f *StreamFeed) Fail(err error) {
	if f.onErr != nil {
		f.onErr(err)
	}
	f.st.finish(f.ctx, StreamFailed, err)
}

// Truncate ends the subscription as StreamTruncated, as a connection that
// breaks before the end event does. A nil err reports a generic closed-stream
// error. After Error it finishes as StreamFailed instead.
func (f *StreamFeed) Truncate(err error) {
	if f.onErr != nil && f.ctx.Err() == nil && f.st.remoteErr() == nil {
		if err == nil {
			err = closedBeforeEnd()
		}
		f.onErr(err)
	}
	f.st.truncated(f.ctx, err)
}

// Cancel ends the subscription as StreamCanceled, as the caller's cancel
// function does, without waiting for the context to propagate.
func (f *StreamFeed) Cancel() { f.st.finish(f.ctx, StreamCanceled, context.Canceled) }

// DeadlineExceeded ends the subscription as StreamDeadlineExceeded, as an
// expired context deadline does.
func (f *StreamFeed) DeadlineExceeded() {
	f.st.finish(f.ctx, StreamDeadlineExceeded, context.DeadlineExceeded)
}

// Codec returns the procedure's codec, which encodes the frames passed to
// Message.
func (f *StreamFeed) Codec() Codec { return f.codec }
