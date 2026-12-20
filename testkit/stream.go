//go:build !js || !wasm

package testkit

import (
	"context"
	"sync"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rpc"
)

// StreamFixture scripts the subscriptions a component opens on one
// rpc.StreamDef[In, Out]. Each Subscribe or SubscribeWith call creates a
// StreamRun that the test drives with typed messages and one terminal outcome;
// the component receives them through its callbacks and rpc.OnDone exactly as
// from a real server. Create one with DeferredStream or MockStream.
type StreamFixture[In, Out any] struct {
	env  *Env
	mu   sync.Mutex
	runs []*StreamRun[In, Out]
	// script, when set, drives each run as it opens (MockStream).
	script func(context.Context, In, *StreamRun[In, Out])
}

// StreamRun is one subscription opened against a StreamFixture. Its methods are
// not safe for concurrent use. After a terminal method (Complete, Fail,
// Truncate, Cancel or DeadlineExceeded) further calls are ignored, so a late
// message from an old run never reaches a component that already moved on.
type StreamRun[In, Out any] struct {
	env     *Env
	in      In
	codec   rpc.Codec
	feed    *rpc.StreamFeed
	flush   bool
	settled bool
}

// DeferredStream registers a manually driven stream fixture for def within env.
// It matches DeferredQuery: nothing is delivered until the test calls the run's
// methods.
func DeferredStream[In, Out any](env *Env, def *rpc.StreamDef[In, Out]) *StreamFixture[In, Out] {
	return registerStream(env, def, nil)
}

// MockStream registers a scripted stream fixture for def within env. fn runs
// synchronously for each subscription, before Subscribe returns, and sends the
// run's messages and terminal outcome. The environment is not flushed while fn
// runs; call env.Flush afterward. A run fn leaves open stays open and can be
// finished later through StreamFixture.Run.
func MockStream[In, Out any](env *Env, def *rpc.StreamDef[In, Out], fn func(context.Context, In, *StreamRun[In, Out])) *StreamFixture[In, Out] {
	return registerStream(env, def, fn)
}

func registerStream[In, Out any](env *Env, def *rpc.StreamDef[In, Out], script func(context.Context, In, *StreamRun[In, Out])) *StreamFixture[In, Out] {
	fx := &StreamFixture[In, Out]{env: env, script: script}
	if env == nil || def == nil {
		return fx
	}
	env.mu.Lock()
	env.rpcMocks[def.Name()] = func(ctx context.Context, kind rpc.ProcedureKind, in any, outPtr any) error {
		feed, ok := outPtr.(*rpc.StreamFeed)
		if !ok || kind != rpc.KindStream {
			return errcode.New(errcode.RPCBadRequest, "stream mock called as a non-stream procedure: "+def.Name(), nil)
		}
		typedIn, _ := in.(In)
		return fx.open(ctx, typedIn, feed)
	}
	env.mu.Unlock()
	return fx
}

func (fx *StreamFixture[In, Out]) open(ctx context.Context, in In, feed *rpc.StreamFeed) error {
	run := &StreamRun[In, Out]{env: fx.env, in: in, codec: feed.Codec(), feed: feed, flush: fx.script == nil}
	fx.mu.Lock()
	fx.runs = append(fx.runs, run)
	fx.mu.Unlock()
	if fx.script != nil {
		fx.script(ctx, in, run)
		run.flush = true
	}
	return nil
}

// Runs returns the subscriptions opened so far, oldest first.
func (fx *StreamFixture[In, Out]) Runs() []*StreamRun[In, Out] {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return append([]*StreamRun[In, Out](nil), fx.runs...)
}

// Calls returns the input of every subscription opened so far, oldest first.
func (fx *StreamFixture[In, Out]) Calls() []In {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	ins := make([]In, len(fx.runs))
	for i, r := range fx.runs {
		ins[i] = r.in
	}
	return ins
}

// Run returns the i-th subscription, or nil when fewer were opened.
func (fx *StreamFixture[In, Out]) Run(i int) *StreamRun[In, Out] {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	if i < 0 || i >= len(fx.runs) {
		return nil
	}
	return fx.runs[i]
}

// Input returns the input the subscription was opened with.
func (r *StreamRun[In, Out]) Input() In { return r.in }

// Context returns the subscription's context.
func (r *StreamRun[In, Out]) Context() context.Context { return r.feed.Context() }

// Done reports whether the run reached its terminal outcome, by the test's
// terminal call or by the component canceling it.
func (r *StreamRun[In, Out]) Done() bool { return r.settled || r.feed.Context().Err() != nil }

func (r *StreamRun[In, Out]) after() {
	if r.flush && r.env != nil {
		r.env.Flush()
	}
}

// Send delivers msg as one stream message.
func (r *StreamRun[In, Out]) Send(msg Out) {
	if r.Done() {
		return
	}
	raw, err := r.codec.Marshal(msg)
	if err != nil {
		r.settle(func() { r.feed.Fail(errcode.New(errcode.RPCBadRequest, "failed to encode stream message", err)) })
		return
	}
	r.feed.Message(raw)
	r.after()
}

// Error delivers an error event without ending the stream. A later Complete
// then finishes as rpc.StreamFailed.
func (r *StreamRun[In, Out]) Error(err error) {
	if r.Done() {
		return
	}
	r.feed.Error(err)
	r.after()
}

// Complete delivers the end event: rpc.StreamCompleted, or rpc.StreamFailed
// after Error.
func (r *StreamRun[In, Out]) Complete() { r.settle(r.feed.End) }

// Fail ends the run as rpc.StreamFailed with err.
func (r *StreamRun[In, Out]) Fail(err error) { r.settle(func() { r.feed.Fail(err) }) }

// Truncate ends the run as rpc.StreamTruncated, as a connection lost before the
// end event does. A nil err uses a generic closed-stream error.
func (r *StreamRun[In, Out]) Truncate(err error) { r.settle(func() { r.feed.Truncate(err) }) }

// Cancel ends the run as rpc.StreamCanceled.
func (r *StreamRun[In, Out]) Cancel() { r.settle(r.feed.Cancel) }

// DeadlineExceeded ends the run as rpc.StreamDeadlineExceeded.
func (r *StreamRun[In, Out]) DeadlineExceeded() { r.settle(r.feed.DeadlineExceeded) }

func (r *StreamRun[In, Out]) settle(fn func()) {
	if r.Done() {
		return
	}
	r.settled = true
	fn()
	r.after()
}
