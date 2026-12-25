package rpc

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// Subscribe opens a server-sent event stream for this StreamDef and invokes
// onMsg for each decoded message or onErr for stream/transport errors.
//
// A connection that drops before the stream's end event is reopened with the
// server's retry: delay (at least 100 ms, backing off up to 30 s while
// connections deliver nothing, waking early on browser "online" events in
// js/wasm, and giving up with an error after 8 empty connections). A reconnect
// re-sends the original request body and adds a Last-Event-ID header, so the
// procedure should resume from LastEventID rather than replay from the start.
func (s *StreamDef[In, Out]) Subscribe(ctx context.Context, in In, onMsg func(Out), onErr func(error)) (cancel func()) {
	return s.SubscribeWith(ctx, in, onMsg, onErr)
}

// SubscribeWith is Subscribe with options. With OnDone the subscription
// reports exactly one StreamResult (completed, failed, truncated, canceled or
// deadline exceeded) after its last callback; SingleAttempt stops native
// reconnects for work that cannot resume.
func (s *StreamDef[In, Out]) SubscribeWith(ctx context.Context, in In, onMsg func(Out), onErr func(error), opts ...SubscribeOption) (cancel func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	var cfg subscribeConfig
	for _, o := range opts {
		if o != nil {
			o(&cfg)
		}
	}
	subCtx, subCancel := context.WithCancel(ctx)
	st := &streamState{single: cfg.single, resume: cfg.resume && !cfg.single, onDone: cfg.onDone, cancel: subCancel}
	rawIn, err := s.m.codec.Marshal(in)
	if err != nil {
		berr := errcode.New(errcode.RPCBadRequest, "failed to encode stream input", err)
		if onErr != nil {
			onErr(berr)
		}
		st.finish(subCtx, StreamFailed, berr)
		subCancel()
		return subCancel
	}
	context.AfterFunc(subCtx, func() { st.finish(subCtx, StreamCanceled, subCtx.Err()) })
	onRaw := func(raw []byte) {
		if !st.enter(subCtx) {
			return
		}
		defer st.exit()
		var out Out
		if err := s.m.codec.Unmarshal(raw, &out); err != nil {
			if onErr != nil {
				onErr(errcode.New(errcode.RPCBadRequest, "failed to decode stream message", err))
			}
			return
		}
		if onMsg != nil {
			onMsg(out)
		}
	}
	onError := func(err error) {
		if onErr == nil || !st.enter(subCtx) {
			return
		}
		defer st.exit()
		onErr(err)
	}
	if fn, ok := transportFromContext(subCtx); ok {
		// Why: a test transport serves the stream, so no connection is opened.
		feed := &StreamFeed{ctx: subCtx, codec: s.m.codec, st: st, onMsg: onRaw, onErr: onError}
		if err := fn(subCtx, s.m.name, KindStream, s.m.codec, in, feed); err != nil {
			feed.Fail(err)
		}
		return subCancel
	}
	subscribeTransport(subCtx, s.m, rawIn, st, onRaw, onError)
	return subCancel
}
