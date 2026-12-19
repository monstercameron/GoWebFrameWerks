package flags

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type coverStubNoSnapSource struct {
	vals map[string]any
	sub  func()
}

func (s *coverStubNoSnapSource) Get(key string) (any, bool) {
	v, ok := s.vals[key]
	return v, ok
}

func (s *coverStubNoSnapSource) Subscribe(fn func()) func() {
	s.sub = fn
	return func() {}
}

type coverStubSwapOnSubSource struct {
	onSubscribe func()
	unsubCalls  atomic.Int32
}

func (s *coverStubSwapOnSubSource) Get(string) (any, bool) { return nil, false }

func (s *coverStubSwapOnSubSource) Subscribe(func()) func() {
	if s.onSubscribe != nil {
		s.onSubscribe()
	}
	return func() {
		s.unsubCalls.Add(1)
	}
}

func TestCoverContextEvaluationAndExposureHooks(t *testing.T) {
	t.Run("nil context and missing provider", func(t *testing.T) {
		if fn := contextExposureHook(nil); fn != nil {
			t.Fatal("contextExposureHook(nil): got non-nil, want nil")
		}
		if Enabled(context.Background(), "x") {
			t.Fatal("Enabled without provider: got true, want false")
		}
		if got := Variant(context.Background(), "x"); got != "" {
			t.Fatalf("Variant without provider: got %q, want empty", got)
		}
		if got := Snapshot(context.Background()); got != nil {
			t.Fatalf("Snapshot without provider: got %v, want nil", got)
		}
		if got := BindEnabled(nil, "x")(rx.Untracked()); got {
			t.Fatal("BindEnabled(nil): got true, want false")
		}
		if got := BindVariant(nil, "x")(rx.Untracked()); got != "" {
			t.Fatalf("BindVariant(nil): got %q, want empty", got)
		}
	})

	t.Run("StaticProvider exposure defaulted tracking including typed nil", func(t *testing.T) {
		var events []ExposureEvent
		baseCtx := WithExposureHook(context.Background(), func(ev ExposureEvent) {
			events = append(events, ev)
		})

		var typedNil *StaticProvider
		nilCtx := WithProvider(baseCtx, typedNil)
		if Enabled(nilCtx, "a") {
			t.Error("typed-nil Enabled: got true, want false")
		}
		if got := Variant(nilCtx, "b"); got != "" {
			t.Errorf("typed-nil Variant: got %q, want empty", got)
		}

		sp := NewStatic(map[string]bool{"on": true}, map[string]string{"color": "red"})
		ctx := WithProvider(baseCtx, sp)
		if !Enabled(ctx, "on") {
			t.Error("Enabled(on): got false, want true")
		}
		if Enabled(ctx, "missing") {
			t.Error("Enabled(missing): got true, want false")
		}
		if got := Variant(ctx, "color"); got != "red" {
			t.Errorf("Variant(color): got %q, want red", got)
		}
		if got := Variant(ctx, "missing_v"); got != "" {
			t.Errorf("Variant(missing_v): got %q, want empty", got)
		}

		want := []struct {
			key       string
			val       any
			defaulted bool
		}{
			{"a", false, true},
			{"b", "", true},
			{"on", true, false},
			{"missing", false, true},
			{"color", "red", false},
			{"missing_v", "", true},
		}
		if len(events) != len(want) {
			t.Fatalf("exposure count: got %d, want %d (%+v)", len(events), len(want), events)
		}
		for i, w := range want {
			if events[i].Key != w.key || events[i].Value != w.val || events[i].Defaulted != w.defaulted {
				t.Errorf("events[%d]: got {Key:%q Value:%v Defaulted:%v}, want %+v",
					i, events[i].Key, events[i].Value, events[i].Defaulted, w)
			}
		}
	})

	t.Run("RemoteFlags BindEnabled and BindVariant with context exposure hook", func(t *testing.T) {
		rootCtx, owner := rx.NewRootContext(context.Background())
		defer owner.Dispose()

		src := NewMemorySource(map[string]any{
			"flag_bool": true,
			"flag_str":  "alpha",
		})
		rf := NewRemoteFlags(rootCtx, src)

		var events []ExposureEvent
		ctx := WithExposureHook(WithProvider(rootCtx, rf), func(ev ExposureEvent) {
			events = append(events, ev)
		})

		getBool := BindEnabled(ctx, "flag_bool")
		getStr := BindVariant(ctx, "flag_str")
		getWrongBool := BindEnabled(ctx, "flag_str")
		getWrongStr := BindVariant(ctx, "flag_bool")

		if !getBool(rx.Untracked()) {
			t.Fatal("getBool: got false, want true")
		}
		if got := getStr(rx.Untracked()); got != "alpha" {
			t.Fatalf("getStr: got %q, want alpha", got)
		}
		if getWrongBool(rx.Untracked()) {
			t.Fatal("getWrongBool: got true, want false")
		}
		if got := getWrongStr(rx.Untracked()); got != "" {
			t.Fatalf("getWrongStr: got %q, want empty", got)
		}

		// Also verify Enabled/Variant via context exposure hook on RemoteFlags.
		if !Enabled(ctx, "flag_bool") || Variant(ctx, "flag_str") != "alpha" {
			t.Fatal("context Enabled/Variant on RemoteFlags returned unexpected values")
		}

		wantDefaulted := []bool{false, false, true, true, false, false}
		if len(events) != len(wantDefaulted) {
			t.Fatalf("events len: got %d, want %d", len(events), len(wantDefaulted))
		}
		for i, wd := range wantDefaulted {
			if events[i].Defaulted != wd {
				t.Errorf("events[%d].Defaulted: got %v, want %v", i, events[i].Defaulted, wd)
			}
		}
	})
}

func TestCoverRemoteFlagsFallbackFailureAndLifecycle(t *testing.T) {
	t.Run("nil RemoteFlags receiver returns fallbacks", func(t *testing.T) {
		var nilRF *RemoteFlags
		nilRF.bump()
		nilRF.SetSource(nil)
		nilRF.Close()
		if v, ok := nilRF.Get("k"); v != nil || ok {
			t.Errorf("nil Get: got (%v, %v), want (nil, false)", v, ok)
		}
		if !nilRF.Bool("k", true) {
			t.Error("nil Bool fallback: got false, want true")
		}
		if got := nilRF.String("k", "fb"); got != "fb" {
			t.Errorf("nil String fallback: got %q, want fb", got)
		}
		if got := nilRF.Snapshot(context.Background()); got != nil {
			t.Errorf("nil Snapshot: got %v, want nil", got)
		}
		if !nilRF.BindBool("k", true)(rx.Untracked()) {
			t.Error("nil BindBool fallback: got false, want true")
		}
		if got := nilRF.BindString("k", "fb")(rx.Untracked()); got != "fb" {
			t.Errorf("nil BindString fallback: got %q, want fb", got)
		}
		if got := nilRF.Bind("k", 99)(rx.Untracked()); got != 99 {
			t.Errorf("nil Bind fallback: got %v, want 99", got)
		}
	})

	t.Run("missing source, type mismatch fallback, and snapshot edges", func(t *testing.T) {
		rf := NewRemoteFlags(context.Background(), nil)
		if rf.Bool("missing", true) != true {
			t.Error("nil-source Bool: want fallback true")
		}
		if got := rf.String("missing", "def"); got != "def" {
			t.Errorf("nil-source String: got %q, want def", got)
		}
		if got := rf.Snapshot(context.Background()); got != nil {
			t.Errorf("nil-source Snapshot: got %v, want nil", got)
		}

		noSnap := &coverStubNoSnapSource{vals: map[string]any{"not_str": 123}}
		rf.SetSource(noSnap)
		if got := rf.String("not_str", "fallback"); got != "fallback" {
			t.Errorf("non-string String: got %q, want fallback", got)
		}
		if got := rf.Snapshot(context.Background()); got != nil {
			t.Errorf("non-snap source Snapshot: got %v, want nil", got)
		}

		emptyMem := NewMemorySource(nil)
		rf.SetSource(emptyMem)
		if got := rf.Snapshot(context.Background()); got != nil {
			t.Errorf("empty MemorySource Snapshot: got %v, want nil", got)
		}

		rf.Close()
		rf.Close() // idempotent
		rf.bump()  // ignored after close
		rf.SetSource(NewMemorySource(map[string]any{"x": true}))
		if got := rf.Bool("x", false); got {
			t.Error("SetSource after Close should be ignored")
		}
	})

	t.Run("SetSource closes stale subscription when replaced during Subscribe", func(t *testing.T) {
		rf := NewRemoteFlags(context.Background(), nil)
		replacement := NewMemorySource(map[string]any{"ok": true})
		racer := &coverStubSwapOnSubSource{}
		racer.onSubscribe = func() {
			rf.SetSource(replacement)
		}
		rf.SetSource(racer)
		if got := racer.unsubCalls.Load(); got != 1 {
			t.Fatalf("stale unsubCalls: got %d, want 1", got)
		}
		if !rf.Bool("ok", false) {
			t.Fatal("replacement source not active")
		}
	})

	t.Run("context cancel stops notifications", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		src := NewMemorySource(map[string]any{"a": false})
		rf := NewRemoteFlags(ctx, src)
		cancel()
		// After cancellation, Close runs asynchronously via AfterFunc; wait deterministically
		// by calling Close directly and confirming subsequent Set doesn't advance version.
		rf.Close()
		before := rf.version.Peek()
		src.Set("a", true)
		if after := rf.version.Peek(); after != before {
			t.Fatalf("version advanced after close: got %d, want %d", after, before)
		}
	})
}

func TestCoverMemorySourceAndBucket(t *testing.T) {
	t.Run("nil MemorySource receiver", func(t *testing.T) {
		var nilM *MemorySource
		if v, ok := nilM.Get("a"); v != nil || ok {
			t.Errorf("nil Get: got (%v, %v)", v, ok)
		}
		unsub := nilM.Subscribe(func() {})
		unsub()
		nilM.Set("a", 1)
		nilM.SetAll(map[string]any{"a": 1})
		nilM.Delete("a")
		if got := nilM.Snapshot(); got != nil {
			t.Errorf("nil Snapshot: got %v, want nil", got)
		}
	})

	t.Run("zero-value MemorySource, SetAll, Delete missing, nil callback", func(t *testing.T) {
		var m MemorySource
		unsubNil := m.Subscribe(nil)
		unsubNil()

		var calls int
		unsub := m.Subscribe(func() { calls++ })
		m.Set("k1", true)
		if calls != 1 {
			t.Fatalf("after Set: got %d calls, want 1", calls)
		}
		m.Delete("missing")
		if calls != 1 {
			t.Fatalf("after Delete(missing): got %d calls, want 1", calls)
		}
		m.SetAll(map[string]any{"k2": false, "k3": "v"})
		if calls != 2 {
			t.Fatalf("after SetAll: got %d calls, want 2", calls)
		}
		if _, ok := m.Get("k1"); ok {
			t.Error("SetAll did not remove previous key k1")
		}
		if v, ok := m.Get("k2"); !ok || v != false {
			t.Errorf("Get(k2): got (%v, %v), want (false, true)", v, ok)
		}
		unsub()
		unsub() // idempotent
		m.Set("k4", true)
		if calls != 2 {
			t.Fatalf("after unsub Set: got %d calls, want 2", calls)
		}
	})

	t.Run("DeterministicBucket range and separator", func(t *testing.T) {
		b1 := DeterministicBucket("ab", "c")
		b2 := DeterministicBucket("a", "bc")
		if b1 >= 100 || b2 >= 100 {
			t.Fatalf("bucket out of [0,99]: b1=%d b2=%d", b1, b2)
		}
		if b1 == b2 {
			t.Errorf("separator failed to distinguish (ab,c) and (a,bc): both %d", b1)
		}
	})
}
