package parallel

import (
	"context"
	"errors"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func assertNoGoroutineLeaks(t *testing.T) {
	t.Helper()
	if p := pprof.Lookup("goroutineleak"); p != nil {
		if n := p.Count(); n > 0 {
			t.Fatalf("got %d leaked goroutines, want 0", n)
		}
	}
}

type pair struct {
	A int
	B string
}

type pairCodec struct{}

func (pairCodec) Marshal(v any) ([]byte, error) {
	p, ok := v.(pair)
	if !ok {
		return nil, ErrRejected
	}
	buf := make([]byte, 8+len(p.B))
	putUint64LE(buf[:8], uint64(p.A))
	copy(buf[8:], p.B)
	return buf, nil
}

func (pairCodec) Unmarshal(data []byte, dst any) error {
	if len(data) < 8 {
		return ErrRejected
	}
	out, ok := dst.(*pair)
	if !ok {
		return ErrRejected
	}
	out.A = int(int64(uint64LE(data[:8])))
	out.B = string(data[8:])
	return nil
}

func TestDefineValidationAndPanics(t *testing.T) {
	reg := NewRegistry()
	_ = Define(reg, "math.square", func(_ context.Context, x int) (int, error) {
		return x * x, nil
	})
	_ = DefineStream(reg, "stream.ticks", func(_ context.Context, n int, emit func(int) error) error {
		for i := 0; i < n; i++ {
			if err := emit(i); err != nil {
				return err
			}
		}
		return nil
	})

	cases := []struct {
		name string
		fn   func()
	}{
		{
			name: "duplicate_task",
			fn: func() {
				Define(reg, "math.square", func(_ context.Context, x int) (int, error) { return x, nil })
			},
		},
		{
			name: "duplicate_across_task_and_stream",
			fn: func() {
				Define(reg, "stream.ticks", func(_ context.Context, x int) (int, error) { return x, nil })
			},
		},
		{
			name: "duplicate_stream",
			fn: func() {
				DefineStream(reg, "math.square", func(_ context.Context, _ int, _ func(int) error) error { return nil })
			},
		},
		{
			name: "empty_name",
			fn: func() {
				Define(reg, "", func(_ context.Context, x int) (int, error) { return x, nil })
			},
		},
		{
			name: "invalid_leading_char",
			fn: func() {
				Define(reg, "-bad", func(_ context.Context, x int) (int, error) { return x, nil })
			},
		},
		{
			name: "invalid_whitespace",
			fn: func() {
				Define(reg, "bad name", func(_ context.Context, x int) (int, error) { return x, nil })
			},
		},
		{
			name: "nil_registry",
			fn: func() {
				Define(nil, "ok.name", func(_ context.Context, x int) (int, error) { return x, nil })
			},
		},
		{
			name: "nil_stream_fn",
			fn: func() {
				DefineStream[int, int](reg, "ok.stream", nil)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				rec := recover()
				if rec == nil {
					t.Fatalf("got nil panic, want errcode.ParallelDupTask")
				}
				err, ok := rec.(error)
				if !ok {
					t.Fatalf("got non-error panic %T, want error", rec)
				}
				code, ok := errcode.CodeOf(err)
				if !ok || code != errcode.ParallelDupTask {
					t.Fatalf("got code %q (%v), want %q", code, ok, errcode.ParallelDupTask)
				}
			}()
			tc.fn()
		})
	}
}

func TestPoolRunFallbackAndPanicContainment(t *testing.T) {
	reg := NewRegistry()
	square := Define(reg, "task.square", func(_ context.Context, x int) (int, error) {
		return x * x, nil
	})
	panicker := Define(reg, "task.panic", func(_ context.Context, _ int) (int, error) {
		panic("boom")
	})

	if got := square.Name(); got != "task.square" {
		t.Fatalf("got %q, want %q", got, "task.square")
	}

	// Fallback execution without bound Pool.
	got, err := square.Run(context.Background(), 7)
	if err != nil {
		t.Fatalf("got err %v, want nil", err)
	}
	if got != 49 {
		t.Fatalf("got %d, want 49", got)
	}

	// Pooled execution with warm workers.
	pool := NewPool(reg, WithMaxWorkers(3), WithWarmWorkers(2))
	t.Cleanup(func() { _ = pool.Close() })
	ctx := pool.BindRuntime(context.Background())

	got, err = square.Run(ctx, 9)
	if err != nil {
		t.Fatalf("got err %v, want nil", err)
	}
	if got != 81 {
		t.Fatalf("got %d, want 81", got)
	}

	// Panic containment returns ErrWorkerDied and pool stays healthy.
	_, err = panicker.Run(ctx, 1)
	if !errors.Is(err, ErrWorkerDied) {
		t.Fatalf("got err %v, want ErrWorkerDied", err)
	}
	if code, ok := errcode.CodeOf(err); !ok || code != errcode.ParallelWorkerDied {
		t.Fatalf("got code %q (%v), want %q", code, ok, errcode.ParallelWorkerDied)
	}

	got, err = square.Run(ctx, 12)
	if err != nil || got != 144 {
		t.Fatalf("got (%d, %v), want (144, nil)", got, err)
	}

	// Unregistered task on another registry is rejected with ErrUnknownTask.
	otherReg := NewRegistry()
	unreg := Define(otherReg, "task.other", func(_ context.Context, x int) (int, error) { return x, nil })
	if _, err := unreg.Run(ctx, 1); !errors.Is(err, ErrUnknownTask) {
		t.Fatalf("got err %v, want ErrUnknownTask", err)
	}

	// Cancelled context returns ctx.Err().
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := square.Run(cctx, 2); !errors.Is(err, context.Canceled) {
		t.Fatalf("got err %v, want context.Canceled", err)
	}

	// Close is idempotent and subsequent Run returns ErrRejected.
	if err := pool.Close(); err != nil {
		t.Fatalf("got err %v, want nil", err)
	}
	if err := pool.Close(); err != nil {
		t.Fatalf("got err %v, want nil on second Close", err)
	}
	if _, err := square.Run(ctx, 2); !errors.Is(err, ErrRejected) {
		t.Fatalf("got err %v, want ErrRejected after Close", err)
	}
	if err := pool.ServeWorker(context.Background()); err != nil {
		t.Fatalf("got err %v, want nil", err)
	}

	assertNoGoroutineLeaks(t)
}

func TestMapOrderFailFastCollectAllAndEmpty(t *testing.T) {
	reg := NewRegistry()

	var calls atomic.Int32
	slowFirst := Define(reg, "map.slowfirst", func(_ context.Context, x int) (int, error) {
		calls.Add(1)
		return x * 10, nil
	})

	pool := NewPool(reg, WithMaxWorkers(4))
	t.Cleanup(func() { _ = pool.Close() })
	ctx := pool.BindRuntime(context.Background())

	// Empty slice -> (nil, nil), 0 workers spawned.
	emptyOut, err := Map(ctx, []int{}, slowFirst)
	if err != nil || emptyOut != nil {
		t.Fatalf("got (%v, %v), want (nil, nil)", emptyOut, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("got %d calls, want 0", calls.Load())
	}

	// Order preservation under out-of-order completion.
	item0Ready := make(chan struct{})
	item1Done := make(chan struct{})
	orderedTask := Define(reg, "map.ordered", func(ctx context.Context, idx int) (int, error) {
		if idx == 0 {
			close(item0Ready)
			select {
			case <-item1Done:
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		} else if idx == 1 {
			<-item0Ready
			defer close(item1Done)
		}
		return idx + 100, nil
	})

	res, err := Map(ctx, []int{0, 1, 2, 3}, orderedTask, WithConcurrency(4))
	if err != nil {
		t.Fatalf("got err %v, want nil", err)
	}
	want := []int{100, 101, 102, 103}
	for i := range want {
		if res[i] != want[i] {
			t.Fatalf("res[%d] = %d, want %d", i, res[i], want[i])
		}
	}

	// Fail-fast cancels remaining items on first error.
	sentinelErr := errors.New("boom")
	started0 := make(chan struct{})
	exited0 := make(chan struct{})
	failFastTask := Define(reg, "map.failfast", func(ctx context.Context, idx int) (int, error) {
		if idx == 0 {
			close(started0)
			<-ctx.Done()
			close(exited0)
			return 0, ctx.Err()
		}
		<-started0
		if idx == 1 {
			return 0, sentinelErr
		}
		<-ctx.Done()
		return 0, ctx.Err()
	})

	_, err = Map(ctx, []int{0, 1, 2}, failFastTask, WithConcurrency(3))
	if !errors.Is(err, sentinelErr) {
		t.Fatalf("got err %v, want sentinelErr", err)
	}
	<-exited0

	// WithCollectAll runs all items and joins errors.
	errA := errors.New("errA")
	errB := errors.New("errB")
	collectTask := Define(reg, "map.collect", func(_ context.Context, idx int) (int, error) {
		switch idx {
		case 1:
			return 0, errA
		case 3:
			return 0, errB
		default:
			return idx * 2, nil
		}
	})
	out, err := Map(ctx, []int{0, 1, 2, 3}, collectTask, WithConcurrency(2), WithCollectAll())
	if !errors.Is(err, errA) || !errors.Is(err, errB) {
		t.Fatalf("got err %v, want joined errA and errB", err)
	}
	if out[0] != 0 || out[2] != 4 {
		t.Fatalf("got out %v, want [0 0 4 0]", out)
	}

	_ = pool.Close()
	assertNoGoroutineLeaks(t)
}

func TestStreamSubscribeAndSyncList(t *testing.T) {
	reg := NewRegistry()

	type row struct {
		ID   int
		Name string
	}

	stream := DefineStream(reg, "list.sync", func(ctx context.Context, _ int, emit func(ListDelta[int, row]) error) error {
		deltas := []ListDelta[int, row]{
			{Op: DeltaSetAll, Items: []row{{ID: 1, Name: "a"}, {ID: 2, Name: "b"}}},
			{Op: DeltaUpsert, Key: 2, Item: row{ID: 2, Name: "b2"}},
			{Op: DeltaUpsert, Key: 3, Item: row{ID: 3, Name: "c"}},
			{Op: DeltaMove, Key: 3, ToIndex: 0},
			{Op: DeltaRemove, Key: 1},
		}
		for _, d := range deltas {
			if err := emit(d); err != nil {
				return err
			}
		}
		<-ctx.Done()
		return ctx.Err()
	})

	pool := NewPool(reg, WithMaxWorkers(2))
	t.Cleanup(func() { _ = pool.Close() })

	rootCtx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)
	ctx := pool.BindRuntime(rootCtx)

	dst := rx.NewKeyedList[int, row](nil, func(r row) int { return r.ID })

	doneCh := make(chan struct{})
	var doneOnce sync.Once
	rx.WatchSync(ctx, func(tr *rx.Track) {
		items := dst.All(tr)
		if len(items) == 2 && items[0].ID == 3 && items[1].ID == 2 && items[1].Name == "b2" {
			doneOnce.Do(func() { close(doneCh) })
		}
	})

	stop := SyncList(ctx, stream, 1, dst, func(err error) {
		t.Errorf("unexpected stream error: %v", err)
	})

	<-doneCh
	stop()

	// Clear delta check via a second short-lived stream.
	clearStream := DefineStream(reg, "list.clear", func(_ context.Context, _ int, emit func(ListDelta[int, row]) error) error {
		return emit(ListDelta[int, row]{Op: DeltaClear})
	})
	clearedCh := make(chan struct{})
	var clearOnce sync.Once
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if dst.Len(tr) == 0 && len(dst.PeekAll()) == 0 {
			clearOnce.Do(func() { close(clearedCh) })
		}
	})
	stop2 := SyncList(ctx, clearStream, 0, dst, nil)
	<-clearedCh
	stop2()

	owner.Dispose()
	_ = pool.Close()
	assertNoGoroutineLeaks(t)
}

func TestTaskResourceAndInterceptor(t *testing.T) {
	reg := NewRegistry()
	double := Define(reg, "task.double", func(_ context.Context, x int) (int, error) {
		return x * 2, nil
	})

	rootCtx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	sig := rx.New(3)
	res := double.Resource(rootCtx, sig.Get)

	readyCh := make(chan int, 4)
	rx.WatchSync(rootCtx, func(tr *rx.Track) {
		if v, ok := res.Data(tr); ok {
			readyCh <- v
		}
	})

	if v := <-readyCh; v != 6 {
		t.Fatalf("got %d, want 6", v)
	}

	sig.Set(10)
	if v := <-readyCh; v != 20 {
		t.Fatalf("got %d, want 20", v)
	}

	// Test WithTaskInterceptor chaining and fallthrough.
	ictx := WithTaskInterceptor(context.Background(), func(_ context.Context, name string, in any) (any, error, bool) {
		if name == "task.double" {
			return in.(int) + 1000, nil, true
		}
		return nil, nil, false
	})
	ictx = WithTaskInterceptor(ictx, func(_ context.Context, name string, _ any) (any, error, bool) {
		return nil, nil, false // fall through to inner interceptor
	})

	got, err := double.Run(ictx, 5)
	if err != nil || got != 1005 {
		t.Fatalf("got (%d, %v), want (1005, nil)", got, err)
	}

	owner.Dispose()
	assertNoGoroutineLeaks(t)
}

func TestBytesTransferAndWireCodecs(t *testing.T) {
	reg := NewRegistry()
	sumBytes := Define(reg, "bytes.sum", func(_ context.Context, b Bytes) (int, error) {
		total := 0
		for _, v := range b {
			total += int(v)
		}
		return total, nil
	})

	buf := Bytes{1, 2, 3, 4}
	sum, err := sumBytes.Run(context.Background(), buf)
	if err != nil || sum != 10 {
		t.Fatalf("got (%d, %v), want (10, nil)", sum, err)
	}
	for i, v := range buf {
		if v != 0 {
			t.Fatalf("sender buf[%d] = %d, want 0 (cleared on send)", i, v)
		}
	}

	// Pointer *Bytes transfer clears caller pointer to nil.
	pbuf := Bytes{5, 6}
	_ = transferInput(&pbuf)
	if pbuf != nil {
		t.Fatalf("got pbuf=%v, want nil", pbuf)
	}

	// Zero-reflect wire fast paths round-trip.
	t.Run("wire_fast_paths", func(t *testing.T) {
		checkRoundTrip(t, Bytes{9, 8, 7}, nil)
		checkRoundTrip(t, []byte{1, 2}, nil)
		checkRoundTrip(t, "hello-wasm", nil)
		checkRoundTrip(t, -42, nil)
		checkRoundTrip(t, int64(-1234567890123), nil)
		checkRoundTrip(t, uint64(9876543210), nil)
		checkRoundTrip(t, 3.14159, nil)
		checkRoundTrip(t, true, nil)
		checkRoundTrip(t, false, nil)
		checkRoundTrip(t, struct{}{}, nil)
		checkRoundTrip(t, pair{A: 7, B: "ok"}, pairCodec{})
	})

	// TaskDef & StreamDef decodeAndRun / decodeAndStream round-trip.
	echoPair := Define(reg, "pair.echo", func(_ context.Context, p pair) (pair, error) {
		return pair{A: p.A + 1, B: p.B + "!"}, nil
	}, WithCodec(pairCodec{}))
	rawIn, _, err := echoPair.encodeInput(pair{A: 10, B: "hi"})
	if err != nil {
		t.Fatalf("encodeInput err: %v", err)
	}
	rawOut, _, err := echoPair.decodeAndRun(context.Background(), rawIn)
	if err != nil {
		t.Fatalf("decodeAndRun err: %v", err)
	}
	decOut, err := echoPair.decodeOutput(rawOut)
	if err != nil {
		t.Fatalf("decodeOutput err: %v", err)
	}
	if p := decOut.(pair); p.A != 11 || p.B != "hi!" {
		t.Fatalf("got %+v, want {11 hi!}", p)
	}

	pairStream := DefineStream(reg, "pair.stream", func(_ context.Context, p pair, emit func(pair) error) error {
		return emit(pair{A: p.A * 2, B: p.B})
	}, WithCodec(pairCodec{}))
	sIn, _, err := pairStream.encodeInput(pair{A: 4, B: "s"})
	if err != nil {
		t.Fatalf("stream encodeInput err: %v", err)
	}
	var streamed []pair
	err = pairStream.decodeAndStream(context.Background(), sIn, func(raw []byte, _ bool) error {
		v, err := pairStream.decodeOutput(raw)
		if err != nil {
			return err
		}
		streamed = append(streamed, v.(pair))
		return nil
	})
	if err != nil || len(streamed) != 1 || streamed[0].A != 8 {
		t.Fatalf("got (%v, %v), want ([{8 s}], nil)", streamed, err)
	}

	// Invalid decode returns ErrRejected.
	if _, err := decodeValue[int](nil, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got err %v, want ErrRejected", err)
	}
	if _, _, err := encodeValue(pair{}, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got err %v, want ErrRejected", err)
	}
}

func checkRoundTrip[T any](t *testing.T, v T, codec rx.Codec) {
	t.Helper()
	raw, _, err := encodeValue(v, codec)
	if err != nil {
		t.Fatalf("encodeValue(%T) err: %v", v, err)
	}
	if _, err := decodeValue[T](raw, codec); err != nil {
		t.Fatalf("decodeValue(%T) err: %v", v, err)
	}
}

func TestSharedRingWrapAround(t *testing.T) {
	if _, err := NewSharedRing(0); err == nil {
		t.Fatalf("got nil err for capacity 0, want error")
	}

	ring, err := NewSharedRing(8)
	if runtime.GOOS == "js" && errors.Is(err, ErrCOIRequired) {
		return
	}
	if err != nil {
		t.Fatalf("NewSharedRing err: %v", err)
	}
	if ring.Capacity() != 8 || ring.Len() != 0 {
		t.Fatalf("got (cap=%d, len=%d), want (8, 0)", ring.Capacity(), ring.Len())
	}

	n, err := ring.Write([]byte("abcdef"))
	if err != nil || n != 6 {
		t.Fatalf("got (%d, %v), want (6, nil)", n, err)
	}

	buf := make([]byte, 4)
	n, err = ring.Read(buf)
	if err != nil || n != 4 || string(buf) != "abcd" {
		t.Fatalf("got (%d, %q, %v), want (4, abcd, nil)", n, string(buf), err)
	}

	// Wrap-around write of 6 bytes into 6 available slots.
	n, err = ring.Write([]byte("123456"))
	if err != nil || n != 6 {
		t.Fatalf("got (%d, %v), want (6, nil)", n, err)
	}
	if ring.Len() != 8 {
		t.Fatalf("got len %d, want 8", ring.Len())
	}

	// Writing when full returns ErrRejected.
	if _, err := ring.Write([]byte("x")); !errors.Is(err, ErrRejected) {
		t.Fatalf("got err %v, want ErrRejected", err)
	}

	out := make([]byte, 8)
	n, err = ring.Read(out)
	if err != nil || n != 8 || string(out) != "ef123456" {
		t.Fatalf("got (%d, %q, %v), want (8, ef123456, nil)", n, string(out), err)
	}

	ring.Reset()
	if ring.Len() != 0 {
		t.Fatalf("got len %d after Reset, want 0", ring.Len())
	}
	if n, err := ring.Read(out); err != nil || n != 0 {
		t.Fatalf("empty Read got (%d, %v), want (0, nil)", n, err)
	}
	if n, err := ring.Write(nil); err != nil || n != 0 {
		t.Fatalf("empty Write got (%d, %v), want (0, nil)", n, err)
	}
	if n, err := ring.Read(nil); err != nil || n != 0 {
		t.Fatalf("nil-buf Read got (%d, %v), want (0, nil)", n, err)
	}

	var nilRing *SharedRing
	if nilRing.Capacity() != 0 || nilRing.Len() != 0 {
		t.Fatalf("nil SharedRing Capacity/Len should be 0")
	}
	nilRing.Reset()
	if _, err := nilRing.Write([]byte("a")); !errors.Is(err, ErrRejected) {
		t.Fatalf("nil Write got %v, want ErrRejected", err)
	}
	if _, err := nilRing.Read(buf); !errors.Is(err, ErrRejected) {
		t.Fatalf("nil Read got %v, want ErrRejected", err)
	}
}

func TestEdgeCasesFallbackStreamAndErrors(t *testing.T) {
	reg := NewRegistry()
	s := DefineStream(reg, "edge.stream", func(_ context.Context, n int, emit func(int) error) error {
		if n < 0 {
			panic(errors.New("neg-err"))
		}
		if n == 99 {
			panic(99)
		}
		for i := 0; i < n; i++ {
			if err := emit(i); err != nil {
				return err
			}
		}
		return nil
	})
	if s.Name() != "edge.stream" {
		t.Fatalf("got %q, want edge.stream", s.Name())
	}

	// Fallback stream without Pool.
	gotCh := make(chan int, 3)
	errCh := make(chan error, 2)
	stop := s.Subscribe(context.Background(), 2, func(v int) { gotCh <- v }, func(e error) { errCh <- e })
	if a, b := <-gotCh, <-gotCh; a != 0 || b != 1 {
		t.Fatalf("got (%d, %d), want (0, 1)", a, b)
	}
	stop()

	// Fallback stream panic with error value.
	stopPanic := s.Subscribe(context.Background(), -1, nil, func(e error) { errCh <- e })
	if e := <-errCh; !errors.Is(e, ErrWorkerDied) {
		t.Fatalf("got err %v, want ErrWorkerDied", e)
	}
	stopPanic()

	// Fallback stream panic with int value.
	stopPanic2 := s.Subscribe(context.Background(), 99, nil, func(e error) { errCh <- e })
	if e := <-errCh; !errors.Is(e, ErrWorkerDied) {
		t.Fatalf("got err %v, want ErrWorkerDied", e)
	}
	stopPanic2()

	// SyncList with nil dst calls onErr(ErrRejected).
	var nilDstErr error
	SyncList[int, int, int](context.Background(), nil, 0, nil, func(e error) { nilDstErr = e })()
	if !errors.Is(nilDstErr, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", nilDstErr)
	}

	// Map without Pool + WithTaskInterceptor.
	tdef := Define(reg, "edge.task", func(_ context.Context, x int) (int, error) { return x + 1, nil })
	mapped, err := Map(context.Background(), []int{1, 2}, tdef)
	if err != nil || mapped[0] != 2 || mapped[1] != 3 {
		t.Fatalf("got (%v, %v), want ([2 3], nil)", mapped, err)
	}

	ictx := WithTaskInterceptor(context.Background(), func(_ context.Context, _ string, in any) (any, error, bool) {
		return in.(int) * 10, nil, true
	})
	mapped, err = Map(ictx, []int{2, 3}, tdef)
	if err != nil || mapped[0] != 20 || mapped[1] != 30 {
		t.Fatalf("got (%v, %v), want ([20 30], nil)", mapped, err)
	}

	// Wire tag mismatch checks.
	strRaw, _, _ := encodeValue("abc", nil)
	if _, err := decodeValue[int](strRaw, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", err)
	}
	if _, err := decodeValue[Bytes](strRaw, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", err)
	}
	if _, err := decodeValue[[]byte](strRaw, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", err)
	}
	if _, err := decodeValue[int64](strRaw, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", err)
	}
	if _, err := decodeValue[uint64](strRaw, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", err)
	}
	if _, err := decodeValue[float64](strRaw, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", err)
	}
	if _, err := decodeValue[bool](strRaw, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", err)
	}
	if _, err := decodeValue[struct{}](strRaw, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", err)
	}
	intRaw, _, _ := encodeValue(1, nil)
	if _, err := decodeValue[string](intRaw, nil); !errors.Is(err, ErrRejected) {
		t.Fatalf("got %v, want ErrRejected", err)
	}

	assertNoGoroutineLeaks(t)
}

type sliceBox struct {
	Label string
	Data  []byte
}

type sliceBoxCodec struct {
	marshalErr   error
	unmarshalErr error
	failOnLabel  string
}

func (c sliceBoxCodec) Marshal(v any) ([]byte, error) {
	if c.marshalErr != nil {
		return nil, c.marshalErr
	}
	b, ok := v.(sliceBox)
	if !ok {
		return nil, ErrRejected
	}
	if c.failOnLabel != "" && b.Label == c.failOnLabel {
		return nil, errors.New("marshal-label-err")
	}
	out := make([]byte, 16+len(b.Label)+len(b.Data))
	putUint64LE(out[:8], uint64(len(b.Label)))
	putUint64LE(out[8:16], uint64(len(b.Data)))
	copy(out[16:], b.Label)
	copy(out[16+len(b.Label):], b.Data)
	return out, nil
}

func (c sliceBoxCodec) Unmarshal(data []byte, dst any) error {
	if c.unmarshalErr != nil {
		return c.unmarshalErr
	}
	if len(data) < 16 {
		return ErrRejected
	}
	out, ok := dst.(*sliceBox)
	if !ok {
		return ErrRejected
	}
	lLen := int(uint64LE(data[:8]))
	dLen := int(uint64LE(data[8:16]))
	if lLen < 0 || dLen < 0 || 16+lLen+dLen > len(data) {
		return ErrRejected
	}
	label := string(data[16 : 16+lLen])
	if c.failOnLabel != "" && label == c.failOnLabel {
		return errors.New("unmarshal-label-err")
	}
	cp := make([]byte, dLen)
	copy(cp, data[16+lLen:16+lLen+dLen])
	*out = sliceBox{Label: label, Data: cp}
	return nil
}

func TestNativeCodecRoundTripNoAliasingAndErrors(t *testing.T) {
	reg := NewRegistry()

	// 1. Built-in []byte fast-path round-trips into fresh copies (no input/output aliasing).
	var (
		sharedOutMu sync.Mutex
		sharedOut   []byte
	)
	mutateBytes := Define(reg, "rt.byteslice", func(_ context.Context, b []byte) ([]byte, error) {
		if len(b) > 0 {
			b[0] = 0xAA
		}
		out := []byte{10, 20, 30}
		sharedOutMu.Lock()
		sharedOut = out
		sharedOutMu.Unlock()
		return out, nil
	})

	// 2. parallel.Bytes transfers ownership and round-trips cleanly.
	mutateTransferBytes := Define(reg, "rt.transferbytes", func(_ context.Context, b Bytes) (Bytes, error) {
		cp := make(Bytes, len(b))
		copy(cp, b)
		if len(b) > 0 {
			b[0] = 0xEE
		}
		return cp, nil
	})

	// 3. Coded struct containing a slice does not alias caller's slice.
	mutateBox := Define(reg, "rt.box", func(_ context.Context, box sliceBox) (sliceBox, error) {
		if len(box.Data) > 0 {
			box.Data[0] ^= 0xFF
		}
		return sliceBox{
			Label: box.Label + "-done",
			Data:  append([]byte(nil), box.Data...),
		}, nil
	}, WithCodec(sliceBoxCodec{}))

	// 4. Uncoded arbitrary struct.
	type plainPair struct {
		A int
		B string
	}
	uncodedTask := Define(reg, "rt.uncoded", func(_ context.Context, p plainPair) (plainPair, error) {
		return plainPair{A: p.A + 1, B: p.B}, nil
	})
	uncodedStream := DefineStream(reg, "rt.uncoded_stream", func(_ context.Context, p plainPair, emit func(plainPair) error) error {
		return emit(p)
	})

	// Default Pool: automatic round-trip for fast-path and WithCodec tasks.
	pool := NewPool(reg, WithMaxWorkers(2))
	t.Cleanup(func() { _ = pool.Close() })
	ctx := pool.BindRuntime(context.Background())

	callerSlice := []byte{1, 2, 3}
	gotOut, err := mutateBytes.Run(ctx, callerSlice)
	if err != nil {
		t.Fatalf("mutateBytes.Run err: %v", err)
	}
	if callerSlice[0] != 1 || callerSlice[1] != 2 || callerSlice[2] != 3 {
		t.Fatalf("caller []byte mutated via worker aliasing: got %v, want [1 2 3]", callerSlice)
	}
	sharedOutMu.Lock()
	sharedOut[0] = 99
	sharedOutMu.Unlock()
	if gotOut[0] != 10 {
		t.Fatalf("returned []byte aliased worker slice: got %v, want [10 20 30]", gotOut)
	}

	// Map also prevents input aliasing across items.
	mIn := [][]byte{{4, 5}, {6, 7}}
	mOut, err := Map(ctx, mIn, mutateBytes, WithConcurrency(2))
	if err != nil {
		t.Fatalf("Map err: %v", err)
	}
	if mIn[0][0] != 4 || mIn[1][0] != 6 || len(mOut) != 2 {
		t.Fatalf("Map aliased caller slices: in=%v out=%v", mIn, mOut)
	}

	// Bytes clears caller buffer and returns fresh copy.
	tBuf := Bytes{7, 8, 9}
	tOut, err := mutateTransferBytes.Run(ctx, tBuf)
	if err != nil {
		t.Fatalf("mutateTransferBytes.Run err: %v", err)
	}
	if tBuf[0] != 0 || tBuf[1] != 0 || tBuf[2] != 0 {
		t.Fatalf("caller Bytes not cleared on send: %v", tBuf)
	}
	if string(tOut) != string([]byte{7, 8, 9}) {
		t.Fatalf("got Bytes out %v, want [7 8 9]", tOut)
	}

	// Coded struct slice isolation.
	origData := []byte{0x01, 0x02}
	boxOut, err := mutateBox.Run(ctx, sliceBox{Label: "item", Data: origData})
	if err != nil {
		t.Fatalf("mutateBox.Run err: %v", err)
	}
	if origData[0] != 0x01 {
		t.Fatalf("caller struct slice was mutated: got %x, want 01", origData[0])
	}
	if boxOut.Label != "item-done" || boxOut.Data[0] != 0xFE {
		t.Fatalf("unexpected boxOut: %+v", boxOut)
	}

	// Default pool allows uncoded structs when WithCodecRoundTrip(true) was not forced.
	uOut, err := uncodedTask.Run(ctx, plainPair{A: 5, B: "ok"})
	if err != nil || uOut.A != 6 {
		t.Fatalf("uncodedTask default pool got (%+v, %v), want ({6 ok}, nil)", uOut, err)
	}

	// Strict WithCodecRoundTrip(true) rejects uncoded structs with FW-PARALLEL-NO-CODEC.
	strictPool := NewPool(reg, WithMaxWorkers(2), WithCodecRoundTrip(true))
	t.Cleanup(func() { _ = strictPool.Close() })
	strictCtx := strictPool.BindRuntime(context.Background())

	if _, err := uncodedTask.Run(strictCtx, plainPair{A: 1}); !errors.Is(err, ErrNoCodec) || !errors.Is(err, ErrRejected) {
		t.Fatalf("uncodedTask strict pool got err %v, want ErrNoCodec", err)
	} else if code, ok := errcode.CodeOf(err); !ok || code != "FW-PARALLEL-NO-CODEC" {
		t.Fatalf("got code %q (%v), want FW-PARALLEL-NO-CODEC", code, ok)
	}

	streamErrCh := make(chan error, 1)
	stopStream := uncodedStream.Subscribe(strictCtx, plainPair{A: 1}, nil, func(err error) {
		streamErrCh <- err
	})
	if err := <-streamErrCh; !errors.Is(err, ErrNoCodec) {
		t.Fatalf("uncodedStream strict pool got err %v, want ErrNoCodec", err)
	}
	stopStream()

	// Codec encode/decode errors surface on native Pool for both tasks and streams.
	errMarshalIn := errors.New("marshal-in-boom")
	errUnmarshalIn := errors.New("unmarshal-in-boom")
	badMarshalIn := Define(reg, "rt.bad_marshal_in", func(_ context.Context, b sliceBox) (sliceBox, error) {
		return b, nil
	}, WithCodec(sliceBoxCodec{marshalErr: errMarshalIn}))
	if _, err := badMarshalIn.Run(ctx, sliceBox{Label: "x"}); !errors.Is(err, errMarshalIn) {
		t.Fatalf("expected input marshal error %v, got %v", errMarshalIn, err)
	}

	badUnmarshalIn := Define(reg, "rt.bad_unmarshal_in", func(_ context.Context, b sliceBox) (sliceBox, error) {
		return b, nil
	}, WithCodec(sliceBoxCodec{unmarshalErr: errUnmarshalIn}))
	if _, err := badUnmarshalIn.Run(ctx, sliceBox{Label: "x"}); !errors.Is(err, errUnmarshalIn) {
		t.Fatalf("expected input unmarshal error %v, got %v", errUnmarshalIn, err)
	}

	badMarshalOut := Define(reg, "rt.bad_marshal_out", func(_ context.Context, b sliceBox) (sliceBox, error) {
		return sliceBox{Label: "fail-out", Data: b.Data}, nil
	}, WithCodec(sliceBoxCodec{failOnLabel: "fail-out"}))
	if _, err := badMarshalOut.Run(ctx, sliceBox{Label: "ok"}); err == nil || err.Error() != "marshal-label-err" {
		t.Fatalf("expected output marshal error, got %v", err)
	}

	badOutStream := DefineStream(reg, "rt.bad_stream_out", func(_ context.Context, _ int, emit func(sliceBox) error) error {
		return emit(sliceBox{Label: "fail-stream"})
	}, WithCodec(sliceBoxCodec{failOnLabel: "fail-stream"}))
	sErrCh := make(chan error, 1)
	stopBad := badOutStream.Subscribe(ctx, 1, nil, func(err error) { sErrCh <- err })
	if err := <-sErrCh; err == nil || err.Error() != "marshal-label-err" {
		t.Fatalf("expected stream output marshal error, got %v", err)
	}
	stopBad()

	// WithCodecRoundTrip(false) disables codec round-tripping on native pools.
	noRTPool := NewPool(reg, WithMaxWorkers(1), WithCodecRoundTrip(false))
	t.Cleanup(func() { _ = noRTPool.Close() })
	noRTCtx := noRTPool.BindRuntime(context.Background())
	if _, err := badMarshalIn.Run(noRTCtx, sliceBox{Label: "x"}); err != nil {
		t.Fatalf("WithCodecRoundTrip(false) should skip codec, got err %v", err)
	}

	_ = pool.Close()
	_ = strictPool.Close()
	_ = noRTPool.Close()
	assertNoGoroutineLeaks(t)
}

func TestPoolCloseConcurrentRunAndSubscribeStress(t *testing.T) {
	reg := NewRegistry()
	task := Define(reg, "stress.add", func(_ context.Context, x int) (int, error) {
		return x + 1, nil
	})
	stream := DefineStream(reg, "stress.stream", func(ctx context.Context, _ int, emit func(int) error) error {
		for i := 0; i < 4; i++ {
			if err := emit(i); err != nil {
				return err
			}
		}
		<-ctx.Done()
		return ctx.Err()
	})

	const iterations = 40
	const workersPerIter = 8
	for iter := 0; iter < iterations; iter++ {
		pool := NewPool(reg, WithMaxWorkers(4))
		ctx := pool.BindRuntime(context.Background())

		startCh := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(workersPerIter*2 + 1)

		for i := 0; i < workersPerIter; i++ {
			i := i
			go func() {
				defer wg.Done()
				<-startCh
				out, err := task.Run(ctx, i)
				if err != nil {
					if !errors.Is(err, ErrRejected) && !errors.Is(err, context.Canceled) {
						t.Errorf("Run unexpected err: %v", err)
					}
					return
				}
				if out != i+1 {
					t.Errorf("Run got %d, want %d", out, i+1)
				}
			}()
			go func() {
				defer wg.Done()
				<-startCh
				stop := stream.Subscribe(ctx, i, func(int) {}, func(err error) {
					if err != nil && !errors.Is(err, ErrRejected) && !errors.Is(err, context.Canceled) {
						t.Errorf("Subscribe unexpected err: %v", err)
					}
				})
				stop()
			}()
		}

		go func() {
			defer wg.Done()
			<-startCh
			if err := pool.Close(); err != nil {
				t.Errorf("Close unexpected err: %v", err)
			}
		}()

		close(startCh)
		wg.Wait()
		_ = pool.Close()
	}

	assertNoGoroutineLeaks(t)
}

func TestPoolDiagnosticsWorkerCountAndFallbackReason(t *testing.T) {
	var nilPool *Pool
	if nilPool.WorkerCount() != 0 {
		t.Fatalf("nil Pool.WorkerCount() = %d, want 0", nilPool.WorkerCount())
	}
	if nilPool.IsUsingWebWorkers() {
		t.Fatal("nil Pool.IsUsingWebWorkers() = true, want false")
	}

	reg := NewRegistry()
	inc := Define(reg, "diag.inc", func(_ context.Context, x int) (int, error) {
		return x + 1, nil
	})

	warm := NewPool(reg, WithMaxWorkers(4), WithWarmWorkers(2))
	if warm.IsUsingWebWorkers() {
		t.Fatal("IsUsingWebWorkers() = true, want false outside browser worker loader")
	}
	wantReason := "native"
	wantWarm := 2
	if runtime.GOOS == "js" {
		wantReason = "worker_unavailable"
		wantWarm = 0
	}
	if got := warm.FallbackReason(); got != wantReason {
		t.Fatalf("FallbackReason() = %q, want %q", got, wantReason)
	}
	if got := warm.WorkerCount(); got != wantWarm {
		t.Fatalf("warm pool WorkerCount() = %d, want %d", got, wantWarm)
	}
	_ = warm.Close()
	if got := warm.WorkerCount(); got != 0 {
		t.Fatalf("closed pool WorkerCount() = %d, want 0", got)
	}

	lazy := NewPool(reg, WithMaxWorkers(3))
	defer lazy.Close()
	if got := lazy.WorkerCount(); got != 0 {
		t.Fatalf("lazy pool initial WorkerCount() = %d, want 0", got)
	}
	ctx := lazy.BindRuntime(context.Background())
	if out, err := inc.Run(ctx, 41); err != nil || out != 42 {
		t.Fatalf("inc.Run got (%d, %v), want (42, nil)", out, err)
	}
	if runtime.GOOS != "js" {
		if got := lazy.WorkerCount(); got < 1 || got > 3 {
			t.Fatalf("lazy pool after Run WorkerCount() = %d, want in [1, 3]", got)
		}
	}
	if err := lazy.Close(); err != nil {
		t.Fatalf("Close err: %v", err)
	}
	if got := lazy.WorkerCount(); got != 0 {
		t.Fatalf("closed lazy pool WorkerCount() = %d, want 0", got)
	}
	assertNoGoroutineLeaks(t)
}

func TestMapCollectAllReturnsContextErrorOnCancel(t *testing.T) {
	reg := NewRegistry()
	baseCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var executed atomic.Int32
	task := Define(reg, "map.collectall.cancel", func(_ context.Context, x int) (int, error) {
		return x * 10, nil
	})

	// Intercept synchronously so item 0 returns (10, nil) while canceling ctx before
	// the worker loop checks runCtx.Err() for item 1, leaving errs all nil.
	ctx := WithTaskInterceptor(baseCtx, func(_ context.Context, _ string, in any) (any, error, bool) {
		x := in.(int)
		executed.Add(1)
		if x == 1 {
			cancel()
		}
		return x * 10, nil, true
	})

	results, err := Map(ctx, []int{1, 2, 3, 4}, task, WithConcurrency(1), WithCollectAll())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Map(WithCollectAll) err = %v, want context.Canceled", err)
	}
	if len(results) != 4 || results[0] != 10 {
		t.Fatalf("expected partial results preserved with results[0]=10, got %v", results)
	}
	if executed.Load() != 1 {
		t.Fatalf("expected cancellation to stop after first item, executed=%d", executed.Load())
	}
	assertNoGoroutineLeaks(t)
}

type anyStringCodec struct{}

func (anyStringCodec) Marshal(v any) ([]byte, error) {
	s, ok := v.(string)
	if !ok {
		return nil, ErrRejected
	}
	return []byte("CODEC:" + s), nil
}

func (anyStringCodec) Unmarshal(data []byte, dst any) error {
	ptr, ok := dst.(*any)
	if !ok || len(data) < 6 || string(data[:6]) != "CODEC:" {
		return ErrRejected
	}
	*ptr = string(data[6:])
	return nil
}

func TestEncodeDecodeValueInterfaceWithCodec(t *testing.T) {
	codec := anyStringCodec{}

	// Even when the dynamic value inside `any` is a string, encodeValue[any] must use wireTagCodec
	// to match decodeValue[any] and supportsWireType[any].
	raw, transferable, err := encodeValue[any](any("hello"), codec)
	if err != nil {
		t.Fatalf("encodeValue[any] err = %v", err)
	}
	if transferable {
		t.Fatalf("encodeValue[any] transferable = true, want false")
	}
	if len(raw) == 0 || raw[0] != wireTagCodec {
		t.Fatalf("encodeValue[any] tag = %v, want wireTagCodec (%d)", raw, wireTagCodec)
	}
	got, err := decodeValue[any](raw, codec)
	if err != nil {
		t.Fatalf("decodeValue[any] err = %v", err)
	}
	if got != "hello" {
		t.Fatalf("decodeValue[any] = %v, want hello", got)
	}

	// End-to-end through a Pool with strict codec round-tripping.
	reg := NewRegistry()
	echo := Define(reg, "iface.echo", func(_ context.Context, v any) (any, error) {
		return v.(string) + "!", nil
	}, WithCodec(codec))

	pool := NewPool(reg, WithMaxWorkers(1), WithCodecRoundTrip(true))
	defer func() { _ = pool.Close() }()
	ctx := pool.BindRuntime(context.Background())

	out, err := echo.Run(ctx, "world")
	if err != nil || out != "world!" {
		t.Fatalf("echo.Run got (%v, %v), want (world!, nil)", out, err)
	}
	_ = pool.Close()
	assertNoGoroutineLeaks(t)
}

func TestWithMinWorkersClampingAndSizing(t *testing.T) {
	// 1. 2-core device heuristic yields defaultMax=1; WithMinWorkers(2) lifts to 2.
	var cfg poolConfig
	WithMinWorkers(2).poolOption(&cfg)
	maxW, warmW := resolvePoolSizing(cfg, 1, true)
	if maxW != 2 || warmW != 2 {
		t.Fatalf("resolvePoolSizing(min=2, defaultMax=1, wasm) = (%d, %d), want (2, 2)", maxW, warmW)
	}

	// 2. Clamping at maxMinWorkers (16).
	var cfgBig poolConfig
	WithMinWorkers(128).poolOption(&cfgBig)
	maxW, warmW = resolvePoolSizing(cfgBig, 1, true)
	if maxW != 16 || warmW != 16 {
		t.Fatalf("resolvePoolSizing(min=128, defaultMax=1, wasm) = (%d, %d), want (16, 16)", maxW, warmW)
	}

	// 3. Explicit WithMaxWorkers caps WithMinWorkers.
	var cfgCapped poolConfig
	WithMinWorkers(4).poolOption(&cfgCapped)
	WithMaxWorkers(2).poolOption(&cfgCapped)
	maxW, warmW = resolvePoolSizing(cfgCapped, 1, false)
	if maxW != 2 || warmW != 2 {
		t.Fatalf("resolvePoolSizing(min=4, max=2, native) = (%d, %d), want (2, 2)", maxW, warmW)
	}

	// 4. Non-positive WithMinWorkers is ignored.
	var cfgZero poolConfig
	WithMinWorkers(0).poolOption(&cfgZero)
	WithMinWorkers(-3).poolOption(&cfgZero)
	maxW, warmW = resolvePoolSizing(cfgZero, 1, false)
	if maxW != 1 || warmW != 0 {
		t.Fatalf("resolvePoolSizing(min<=0, defaultMax=1, native) = (%d, %d), want (1, 0)", maxW, warmW)
	}

	// 5. End-to-end Pool with WithMinWorkers(2):
	// On native Go, pre-spawns 2 workers; on js/wasm without browser Web Workers
	// (e.g. Node gowasmexec), falls back cleanly with Size()==0 while still
	// resolving maxWorkers and warmWorkers to at least 2.
	reg := NewRegistry()
	pool := NewPool(reg, WithMinWorkers(2))
	defer func() { _ = pool.Close() }()
	wantWorkers := 2
	if runtime.GOOS == "js" && !pool.IsUsingWebWorkers() {
		wantWorkers = 0
	}
	if pool.maxWorkers < 2 || pool.warmWorkers < 2 {
		t.Fatalf("pool sizing = (max=%d, warm=%d), want both >= 2", pool.maxWorkers, pool.warmWorkers)
	}
	if got := pool.Size(); got != wantWorkers {
		t.Fatalf("pool.Size() = %d, want %d", got, wantWorkers)
	}
	if got := pool.WorkerCount(); got != wantWorkers {
		t.Fatalf("pool.WorkerCount() = %d, want %d", got, wantWorkers)
	}
	_ = pool.Close()
	assertNoGoroutineLeaks(t)
}

func TestPoolFallbackActiveSignalAndWarning(t *testing.T) {
	// Nil pool reports fallback active both imperatively and reactively.
	var nilPool *Pool
	if !nilPool.IsFallbackActive() {
		t.Fatal("nil Pool.IsFallbackActive() = false, want true")
	}
	if !nilPool.IsFallback(rx.Untracked()) {
		t.Fatal("nil Pool.FallbackSignal() = false, want true")
	}
	if nilPool.Size() != 0 {
		t.Fatalf("nil Pool.Size() = %d, want 0", nilPool.Size())
	}

	// Native OS-thread pool reports IsFallbackActive() == false with Size() == 1;
	// js/wasm without browser Web Workers reports IsFallbackActive() == true with Size() == 0.
	reg := NewRegistry()
	pool := NewPool(reg, WithMaxWorkers(2), WithWarmWorkers(1))
	defer func() { _ = pool.Close() }()
	wantFallback := runtime.GOOS == "js" && !pool.IsUsingWebWorkers()
	wantSize := 1
	if wantFallback {
		wantSize = 0
	}
	if got := pool.IsFallbackActive(); got != wantFallback {
		t.Fatalf("Pool.IsFallbackActive() = %v, want %v", got, wantFallback)
	}
	if got := pool.IsFallback(rx.Untracked()); got != wantFallback {
		t.Fatalf("Pool.FallbackSignal() = %v, want %v", got, wantFallback)
	}
	if got := pool.Size(); got != wantSize {
		t.Fatalf("pool.Size() = %d, want %d", got, wantSize)
	}

	// Verify reactive tracking works via FallbackSignal().
	rootCtx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	var observed []bool
	rx.WatchSync(rootCtx, func(tr *rx.Track) {
		observed = append(observed, pool.IsFallback(tr))
	})
	if len(observed) != 1 || observed[0] != wantFallback {
		t.Fatalf("observed fallback signal = %v, want [%v]", observed, wantFallback)
	}
	pool.fallbackSig.Set(!wantFallback)
	if len(observed) != 2 || observed[1] != !wantFallback {
		t.Fatalf("observed fallback signal after update = %v, want [%v %v]", observed, wantFallback, !wantFallback)
	}

	// Verify coded dev warning contains FW-PAR-FALLBACK and reason.
	warn := formatFallbackWarning("worker_unavailable")
	const wantPrefix = "FW-PAR-FALLBACK: Web Workers unavailable; falling back to single-threaded execution"
	if !strings.Contains(warn, wantPrefix) {
		t.Fatalf("formatFallbackWarning = %q, want substring %q", warn, wantPrefix)
	}
	if !strings.Contains(warn, "worker_unavailable") {
		t.Fatalf("formatFallbackWarning = %q, want reason", warn)
	}
}
