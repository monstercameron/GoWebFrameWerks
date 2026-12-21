//go:build !js || !wasm

package testkit_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rpc"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// streamTrace records what a subscription delivered. A canceled run reports
// its result from a context.AfterFunc goroutine, so every access goes through
// mu and a test that needs the result waits on resultCh first.
type streamTrace struct {
	mu      sync.Mutex
	msgs    []string
	errs    []error
	results []rpc.StreamResult
	done    chan struct{}
}

// resultCh returns a channel closed after the first terminal result.
func (tr *streamTrace) resultCh() chan struct{} {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.done == nil {
		tr.done = make(chan struct{})
	}
	return tr.done
}

func (tr *streamTrace) snapshot() (msgs []string, errs []error, results []rpc.StreamResult) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return slices.Clone(tr.msgs), slices.Clone(tr.errs), slices.Clone(tr.results)
}

func subscribeTrace(ctx context.Context, def *rpc.StreamDef[string, string], in string, tr *streamTrace) func() {
	done := tr.resultCh()
	return def.SubscribeWith(ctx, in,
		func(s string) {
			tr.mu.Lock()
			tr.msgs = append(tr.msgs, s)
			tr.mu.Unlock()
		},
		func(err error) {
			tr.mu.Lock()
			tr.errs = append(tr.errs, err)
			tr.mu.Unlock()
		},
		rpc.OnDone(func(r rpc.StreamResult) {
			tr.mu.Lock()
			tr.results = append(tr.results, r)
			first := len(tr.results) == 1
			tr.mu.Unlock()
			if first {
				close(done)
			}
		}))
}

func TestDeferredStreamOutcomes(t *testing.T) {
	boom := errors.New("provider failed")
	tests := []struct {
		name     string
		drive    func(r *testkit.StreamRun[string, string])
		want     rpc.StreamOutcome
		wantMsgs []string
		wantErrs int
	}{
		{"completed", func(r *testkit.StreamRun[string, string]) { r.Send("a"); r.Send("b"); r.Complete() }, rpc.StreamCompleted, []string{"a", "b"}, 0},
		{"failed", func(r *testkit.StreamRun[string, string]) { r.Send("a"); r.Fail(boom) }, rpc.StreamFailed, []string{"a"}, 1},
		{"error event then end", func(r *testkit.StreamRun[string, string]) { r.Error(boom); r.Complete() }, rpc.StreamFailed, nil, 1},
		{"truncated", func(r *testkit.StreamRun[string, string]) { r.Send("a"); r.Truncate(nil) }, rpc.StreamTruncated, []string{"a"}, 1},
		{"canceled", func(r *testkit.StreamRun[string, string]) { r.Send("a"); r.Cancel() }, rpc.StreamCanceled, []string{"a"}, 0},
		{"deadline", func(r *testkit.StreamRun[string, string]) { r.DeadlineExceeded() }, rpc.StreamDeadlineExceeded, nil, 0},
		{"late send ignored", func(r *testkit.StreamRun[string, string]) { r.Complete(); r.Send("late"); r.Fail(boom) }, rpc.StreamCompleted, nil, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := testkit.New(t)
			def := rpc.Stream[string, string](rpc.NewRegistry(), "fx.outcomes")
			fx := testkit.DeferredStream(env, def)
			var tr streamTrace
			subscribeTrace(env.Ctx(), def, "prompt", &tr)
			if got := fx.Calls(); !slices.Equal(got, []string{"prompt"}) {
				t.Fatalf("calls got %v, want [prompt]", got)
			}
			tc.drive(fx.Run(0))
			<-tr.resultCh()
			msgs, errs, results := tr.snapshot()
			if len(results) != 1 || results[0].Outcome != tc.want {
				t.Fatalf("results got %+v, want one %v", results, tc.want)
			}
			if !slices.Equal(msgs, tc.wantMsgs) {
				t.Fatalf("messages got %v, want %v", msgs, tc.wantMsgs)
			}
			if len(errs) != tc.wantErrs {
				t.Fatalf("errors got %v, want %d", errs, tc.wantErrs)
			}
			if tc.want == rpc.StreamFailed && !errors.Is(results[0].Err, boom) {
				t.Fatalf("result error got %v, want %v", results[0].Err, boom)
			}
		})
	}
}

// TestDeferredStreamOverlap checks that a UI keyed by run ignores a late
// result from the superseded subscription.
func TestDeferredStreamOverlap(t *testing.T) {
	env := testkit.New(t)
	def := rpc.Stream[string, string](rpc.NewRegistry(), "fx.overlap")
	fx := testkit.DeferredStream(env, def)

	var shown []string
	var current int
	open := func(in string) func() {
		id := current + 1
		current = id
		return def.SubscribeWith(env.Ctx(), in, func(s string) {
			if id == current {
				shown = append(shown, s)
			}
		}, nil)
	}
	open("old")
	open("new")
	if got := fx.Calls(); !slices.Equal(got, []string{"old", "new"}) {
		t.Fatalf("calls got %v, want [old new]", got)
	}
	fx.Run(1).Send("new-1")
	fx.Run(0).Send("old-late")
	fx.Run(1).Send("new-2")
	if want := []string{"new-1", "new-2"}; !slices.Equal(shown, want) {
		t.Fatalf("shown got %v, want %v", shown, want)
	}
}

func TestDeferredStreamComponentCancel(t *testing.T) {
	env := testkit.New(t)
	def := rpc.Stream[string, string](rpc.NewRegistry(), "fx.cancel")
	fx := testkit.DeferredStream(env, def)
	var tr streamTrace
	cancel := subscribeTrace(env.Ctx(), def, "x", &tr)
	cancel()
	fx.Run(0).Send("late")
	fx.Run(0).Complete()
	if msgs, _, _ := tr.snapshot(); len(msgs) != 0 {
		t.Fatalf("messages after cancel got %v, want none", msgs)
	}
	if !fx.Run(0).Done() {
		t.Fatal("run not done after the component canceled")
	}
}

func TestMockStreamScript(t *testing.T) {
	env := testkit.New(t)
	def := rpc.Stream[string, string](rpc.NewRegistry(), "fx.script")
	testkit.MockStream(env, def, func(_ context.Context, in string, r *testkit.StreamRun[string, string]) {
		r.Send(in + "-1")
		r.Send(in + "-2")
		r.Truncate(errors.New("dropped"))
	})
	var tr streamTrace
	subscribeTrace(env.Ctx(), def, "q", &tr)
	<-tr.resultCh()
	msgs, _, results := tr.snapshot()
	if want := []string{"q-1", "q-2"}; !slices.Equal(msgs, want) {
		t.Fatalf("messages got %v, want %v", msgs, want)
	}
	if len(results) != 1 || results[0].Outcome != rpc.StreamTruncated {
		t.Fatalf("results got %+v, want one truncated", results)
	}
}

func TestUnmockedStreamFails(t *testing.T) {
	env := testkit.New(t)
	def := rpc.Stream[string, string](rpc.NewRegistry(), "fx.unmocked")
	var tr streamTrace
	subscribeTrace(env.Ctx(), def, "x", &tr)
	<-tr.resultCh()
	if _, _, results := tr.snapshot(); len(results) != 1 || results[0].Outcome != rpc.StreamFailed {
		t.Fatalf("results got %+v, want one failed", results)
	}
}

// TestDeferredStreamCancelInCallback checks that a component that cancels its
// subscription from a message callback gets one canceled result and no later
// message, error or result, even though the script keeps driving the run.
func TestDeferredStreamCancelInCallback(t *testing.T) {
	boom := errors.New("provider failed")
	tests := []struct {
		name  string
		after func(r *testkit.StreamRun[string, string])
	}{
		{"send", func(r *testkit.StreamRun[string, string]) { r.Send("b") }},
		{"error then complete", func(r *testkit.StreamRun[string, string]) { r.Error(boom); r.Complete() }},
		{"complete", func(r *testkit.StreamRun[string, string]) { r.Complete() }},
		{"fail", func(r *testkit.StreamRun[string, string]) { r.Fail(boom) }},
		{"truncate", func(r *testkit.StreamRun[string, string]) { r.Truncate(boom) }},
		{"deadline", func(r *testkit.StreamRun[string, string]) { r.DeadlineExceeded() }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := testkit.New(t)
			def := rpc.Stream[string, string](rpc.NewRegistry(), "fx.cancelcb")
			fx := testkit.DeferredStream(env, def)
			var (
				tr     streamTrace
				cancel func()
				done   = make(chan struct{})
			)
			cancel = def.SubscribeWith(env.Ctx(), "x",
				func(s string) {
					tr.mu.Lock()
					tr.msgs = append(tr.msgs, s)
					tr.mu.Unlock()
					cancel()
				},
				func(err error) {
					tr.mu.Lock()
					tr.errs = append(tr.errs, err)
					tr.mu.Unlock()
				},
				rpc.OnDone(func(r rpc.StreamResult) {
					tr.mu.Lock()
					tr.results = append(tr.results, r)
					tr.mu.Unlock()
					close(done)
				}))
			fx.Run(0).Send("a")
			tc.after(fx.Run(0))
			// Why: cancellation reaches the stream through context.AfterFunc on another
			// goroutine, so the canceled result may arrive after cancel returns.
			<-done
			msgs, errs, results := tr.snapshot()
			if !slices.Equal(msgs, []string{"a"}) {
				t.Fatalf("messages got %v, want [a]", msgs)
			}
			if len(errs) != 0 {
				t.Fatalf("errors got %v, want none", errs)
			}
			if len(results) != 1 || results[0].Outcome != rpc.StreamCanceled {
				t.Fatalf("results got %+v, want one canceled", results)
			}
		})
	}
}

// TestDeferredStreamCancelThenTerminal checks that a terminal call after the
// component canceled changes nothing: one canceled result, and the second of
// two overlapping runs still ends with its own outcome.
func TestDeferredStreamCancelThenTerminal(t *testing.T) {
	env := testkit.New(t)
	def := rpc.Stream[string, string](rpc.NewRegistry(), "fx.cancelterm")
	fx := testkit.DeferredStream(env, def)
	var old, cur streamTrace
	cancelOld := subscribeTrace(env.Ctx(), def, "old", &old)
	subscribeTrace(env.Ctx(), def, "new", &cur)
	fx.Run(0).Send("old-1")
	cancelOld()
	fx.Run(0).Send("old-late")
	fx.Run(0).Complete()
	fx.Run(0).Fail(errors.New("late failure"))
	fx.Run(1).Send("new-1")
	fx.Run(1).Complete()
	<-old.resultCh()
	<-cur.resultCh()
	oldMsgs, oldErrs, oldResults := old.snapshot()
	curMsgs, _, curResults := cur.snapshot()
	if !slices.Equal(oldMsgs, []string{"old-1"}) || len(oldResults) != 1 || oldResults[0].Outcome != rpc.StreamCanceled {
		t.Fatalf("old run got msgs %v results %+v, want [old-1] and one canceled", oldMsgs, oldResults)
	}
	if len(oldErrs) != 0 {
		t.Fatalf("old run errors got %v, want none", oldErrs)
	}
	if !slices.Equal(curMsgs, []string{"new-1"}) || len(curResults) != 1 || curResults[0].Outcome != rpc.StreamCompleted {
		t.Fatalf("new run got msgs %v results %+v, want [new-1] and one completed", curMsgs, curResults)
	}
}
