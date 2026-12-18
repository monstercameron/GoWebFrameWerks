package flags_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/flags"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestRemoteFlagsReactiveUpdatesAndExposure(t *testing.T) {
	rootCtx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	src := flags.NewMemorySource(map[string]any{
		"dark_mode": true,
		"cta_color": "blue",
		"limit":     42,
	})

	var mu sync.Mutex
	var events []flags.ExposureEvent
	rf := flags.NewRemoteFlags(rootCtx, src, flags.WithOnExposure(func(ev flags.ExposureEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}))

	ctx := flags.WithProvider(rootCtx, rf)

	if !flags.Enabled(ctx, "dark_mode") {
		t.Fatal("Enabled(dark_mode) = false, want true")
	}
	if got := flags.Variant(ctx, "cta_color"); got != "blue" {
		t.Fatalf("Variant(cta_color) = %q, want blue", got)
	}
	if flags.Enabled(ctx, "missing_flag") {
		t.Fatal("Enabled(missing_flag) = true, want false")
	}
	// Type mismatch on bool flag defaults to false with Defaulted=true.
	if flags.Enabled(ctx, "cta_color") {
		t.Fatal("Enabled(string flag) = true, want false")
	}
	if got, ok := rf.Get("limit"); !ok || got != 42 {
		t.Fatalf("Get(limit) = (%v, %v), want (42, true)", got, ok)
	}

	mu.Lock()
	if len(events) != 5 {
		t.Fatalf("exposure count = %d, want 5", len(events))
	}
	if events[0].Key != "dark_mode" || events[0].Value != true || events[0].Defaulted || events[0].Timestamp.IsZero() {
		t.Errorf("events[0] = %+v", events[0])
	}
	if events[1].Key != "cta_color" || events[1].Value != "blue" || events[1].Defaulted {
		t.Errorf("events[1] = %+v", events[1])
	}
	if events[2].Key != "missing_flag" || events[2].Value != false || !events[2].Defaulted {
		t.Errorf("events[2] = %+v, want Defaulted=true", events[2])
	}
	if events[3].Key != "cta_color" || events[3].Value != false || !events[3].Defaulted {
		t.Errorf("events[3] = %+v, want Defaulted=true for type mismatch", events[3])
	}
	if events[4].Key != "limit" || events[4].Value != 42 || events[4].Defaulted {
		t.Errorf("events[4] = %+v", events[4])
	}
	mu.Unlock()

	// Reactive bindings update live when MemorySource changes.
	darkMemo := rx.NewMemo(ctx, flags.BindEnabled(ctx, "dark_mode"))
	ctaMemo := rx.NewMemo(ctx, flags.BindVariant(ctx, "cta_color"))
	rawMemo := rx.NewMemoEqual(ctx, nil, rf.Bind("limit", 10))

	if !darkMemo.Get(rx.Untracked()) || ctaMemo.Get(rx.Untracked()) != "blue" || rawMemo.Get(rx.Untracked()) != 42 {
		t.Fatal("unexpected initial memo values")
	}

	src.Set("dark_mode", false)
	src.Set("cta_color", "green")
	src.Delete("limit")
	rx.Flush(ctx)

	if darkMemo.Get(rx.Untracked()) {
		t.Error("darkMemo did not update to false")
	}
	if got := ctaMemo.Get(rx.Untracked()); got != "green" {
		t.Errorf("ctaMemo = %q, want green", got)
	}
	if got := rawMemo.Get(rx.Untracked()); got != 10 {
		t.Errorf("rawMemo after Delete = %v, want fallback 10", got)
	}

	// Snapshot returns detached copy of boolean flags.
	snap := flags.Snapshot(ctx)
	if len(snap) != 1 || snap["dark_mode"] {
		t.Fatalf("Snapshot() = %v, want dark_mode=false", snap)
	}
	snap["dark_mode"] = true
	if flags.Enabled(ctx, "dark_mode") {
		t.Error("Snapshot mutation leaked into MemorySource")
	}

	// SetSource swaps source and updates reactive getters.
	src2 := flags.NewMemorySource(map[string]any{"dark_mode": true, "cta_color": "purple"})
	rf.SetSource(src2)
	rx.Flush(ctx)
	if !darkMemo.Get(rx.Untracked()) || ctaMemo.Get(rx.Untracked()) != "purple" {
		t.Fatalf("SetSource did not update memos: dark=%v cta=%q", darkMemo.Get(rx.Untracked()), ctaMemo.Get(rx.Untracked()))
	}
	// Old source updates must no longer affect rf.
	src.Set("dark_mode", false)
	rx.Flush(ctx)
	if !darkMemo.Get(rx.Untracked()) {
		t.Error("old source still affected RemoteFlags after SetSource")
	}
}

type spySource struct {
	unsubCalls atomic.Int32
	unsubCh    chan struct{}
}

func (s *spySource) Get(string) (any, bool) { return true, true }
func (s *spySource) Subscribe(func()) func() {
	return func() {
		if s.unsubCalls.Add(1) == 1 && s.unsubCh != nil {
			close(s.unsubCh)
		}
	}
}

func TestRemoteFlagsOwnerAndContextCleanup(t *testing.T) {
	t.Run("owner dispose unsubscribes", func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		spy := &spySource{}
		_ = flags.NewRemoteFlags(ctx, spy)
		owner.Dispose()
		if got := spy.unsubCalls.Load(); got != 1 {
			t.Fatalf("unsubCalls = %d, want 1", got)
		}
	})

	t.Run("context cancel unsubscribes", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		spy := &spySource{unsubCh: make(chan struct{})}
		_ = flags.NewRemoteFlags(ctx, spy)
		cancel()
		select {
		case <-spy.unsubCh:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for unsubscribe after context cancel")
		}
		if got := spy.unsubCalls.Load(); got != 1 {
			t.Fatalf("unsubCalls after cancel = %d, want 1", got)
		}
	})
}

func TestContextExposureHookWithStaticAndMissingProvider(t *testing.T) {
	var events []flags.ExposureEvent
	hook := func(ev flags.ExposureEvent) {
		events = append(events, ev)
	}

	// Without provider -> Defaulted=true.
	ctxNoProv := flags.WithExposureHook(context.Background(), hook)
	_ = flags.Enabled(ctxNoProv, "x")
	_ = flags.Variant(ctxNoProv, "y")

	// With StaticProvider -> accurate Defaulted flag.
	sp := flags.NewStatic(map[string]bool{"on": true}, map[string]string{"v": "A"})
	ctxStatic := flags.WithExposureHook(flags.WithProvider(context.Background(), sp), hook)
	_ = flags.Enabled(ctxStatic, "on")
	_ = flags.Enabled(ctxStatic, "absent")
	_ = flags.Variant(ctxStatic, "v")
	_ = flags.Variant(ctxStatic, "absent_v")

	if len(events) != 6 {
		t.Fatalf("got %d events, want 6", len(events))
	}
	wantDefaulted := []bool{true, true, false, true, false, true}
	for i, w := range wantDefaulted {
		if events[i].Defaulted != w {
			t.Errorf("events[%d] (%s) Defaulted = %v, want %v", i, events[i].Key, events[i].Defaulted, w)
		}
	}
}

func TestRemoteFlagsConcurrentAccess(t *testing.T) {
	src := flags.NewMemorySource(map[string]any{"flag": true})
	rf := flags.NewRemoteFlags(context.Background(), src)
	defer rf.Close()

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				src.Set("flag", (id+j)%2 == 0)
				_ = rf.Bool("flag", false)
				_ = rf.Snapshot(context.Background())
			}
		}(i)
	}
	wg.Wait()
}
