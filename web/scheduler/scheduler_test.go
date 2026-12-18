package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestYield(t *testing.T) {
	if err := Yield(context.Background()); err != nil {
		t.Fatalf("Yield(background) = %v, want nil", err)
	}
	if err := Yield(nil); err != nil {
		t.Fatalf("Yield(nil) = %v, want nil", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Yield(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Yield(cancelled) = %v, want context.Canceled", err)
	}

	dlCtx, dlCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer dlCancel()
	if err := Yield(dlCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Yield(expired) = %v, want context.DeadlineExceeded", err)
	}
}

func TestPostTask(t *testing.T) {
	priorities := []Priority{
		PriorityUserBlocking,
		PriorityUserVisible,
		PriorityBackground,
		"",
		Priority("custom"),
	}
	for _, p := range priorities {
		ran := false
		if err := PostTask(context.Background(), p, func() { ran = true }); err != nil {
			t.Fatalf("PostTask(%q) = %v, want nil", p, err)
		}
		if !ran {
			t.Fatalf("PostTask(%q) did not run callback", p)
		}
	}

	if err := PostTask(nil, PriorityUserVisible, nil); err != nil {
		t.Fatalf("PostTask(nil, _, nil) = %v, want nil", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	err := PostTask(ctx, PriorityUserBlocking, func() { ran = true })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("PostTask(cancelled) = %v, want context.Canceled", err)
	}
	if ran {
		t.Fatal("PostTask ran callback on cancelled context")
	}
}

func TestRequestIdle(t *testing.T) {
	dl, err := RequestIdle(context.Background(), 50*time.Millisecond)
	if err != nil {
		t.Fatalf("RequestIdle(background) error = %v", err)
	}
	if dl.TimeRemainingMs != 16 || dl.DidTimeout {
		t.Fatalf("RequestIdle(background) = %+v, want {TimeRemainingMs:16 DidTimeout:false}", dl)
	}

	dl2, err := RequestIdle(nil, 0)
	if err != nil || dl2.TimeRemainingMs != 16 || dl2.DidTimeout {
		t.Fatalf("RequestIdle(nil, 0) = (%+v, %v), want ({16, false}, nil)", dl2, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = RequestIdle(ctx, 10*time.Millisecond)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RequestIdle(cancelled) = %v, want context.Canceled", err)
	}
}

func TestNormalizePriority(t *testing.T) {
	if got := normalizePriority(PriorityUserBlocking); got != PriorityUserBlocking {
		t.Fatalf("got %q", got)
	}
	if got := normalizePriority(PriorityUserVisible); got != PriorityUserVisible {
		t.Fatalf("got %q", got)
	}
	if got := normalizePriority(PriorityBackground); got != PriorityBackground {
		t.Fatalf("got %q", got)
	}
	if got := normalizePriority(""); got != PriorityUserVisible {
		t.Fatalf("empty priority normalized to %q, want %q", got, PriorityUserVisible)
	}
	if got := normalizePriority("unknown"); got != PriorityUserVisible {
		t.Fatalf("unknown priority normalized to %q, want %q", got, PriorityUserVisible)
	}
}

func TestForEachChunked(t *testing.T) {
	origYield := yieldImpl
	t.Cleanup(func() { yieldImpl = origYield })

	t.Run("processes all items and yields exactly between chunks", func(t *testing.T) {
		cases := []struct {
			name       string
			count      int
			chunkSize  int
			wantYields int
		}{
			{"empty", 0, 3, 0},
			{"single chunk exact", 3, 3, 0},
			{"single chunk under", 2, 5, 0},
			{"two chunks exact", 6, 3, 1},
			{"four chunks with remainder", 10, 3, 3},
			{"default chunk size when <= 0", 130, 0, 2},
			{"negative chunk size uses default", 65, -10, 1},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				yields := 0
				yieldImpl = func(ctx context.Context) error {
					yields++
					return origYield(ctx)
				}

				items := make([]int, tc.count)
				for i := range items {
					items[i] = i * 10
				}

				var seenIdx []int
				var seenVal []int
				err := ForEachChunked(context.Background(), items, tc.chunkSize, func(index int, item int) error {
					seenIdx = append(seenIdx, index)
					seenVal = append(seenVal, item)
					return nil
				})
				if err != nil {
					t.Fatalf("ForEachChunked error = %v", err)
				}
				if len(seenIdx) != tc.count {
					t.Fatalf("processed %d items, want %d", len(seenIdx), tc.count)
				}
				for i := 0; i < tc.count; i++ {
					if seenIdx[i] != i || seenVal[i] != i*10 {
						t.Fatalf("item %d: got (%d, %d), want (%d, %d)", i, seenIdx[i], seenVal[i], i, i*10)
					}
				}
				if yields != tc.wantYields {
					t.Fatalf("yields = %d, want %d", yields, tc.wantYields)
				}
			})
		}
	})

	t.Run("nil callback and nil context", func(t *testing.T) {
		yields := 0
		yieldImpl = func(ctx context.Context) error {
			yields++
			return origYield(ctx)
		}

		if err := ForEachChunked(nil, []string{"a", "b"}, 1, nil); err != nil {
			t.Fatalf("ForEachChunked(nil, items, 1, nil) = %v, want nil", err)
		}
		if yields != 0 {
			t.Fatalf("yields = %d, want 0", yields)
		}
	})

	t.Run("stops on callback error", func(t *testing.T) {
		yields := 0
		yieldImpl = func(ctx context.Context) error {
			yields++
			return origYield(ctx)
		}

		sentinel := errors.New("boom")
		items := []int{0, 1, 2, 3, 4, 5, 6}
		processed := 0
		err := ForEachChunked(context.Background(), items, 2, func(index int, item int) error {
			processed++
			if index == 3 {
				return sentinel
			}
			return nil
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want %v", err, sentinel)
		}
		if processed != 4 {
			t.Fatalf("processed = %d, want 4", processed)
		}
		if yields != 1 {
			t.Fatalf("yields = %d, want 1", yields)
		}
	})

	t.Run("stops on pre-cancelled context", func(t *testing.T) {
		yieldImpl = origYield
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		processed := 0
		err := ForEachChunked(ctx, []int{1, 2, 3}, 1, func(int, int) error {
			processed++
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if processed != 0 {
			t.Fatalf("processed = %d, want 0", processed)
		}
	})

	t.Run("stops when cancelled mid-chunk", func(t *testing.T) {
		yields := 0
		yieldImpl = func(ctx context.Context) error {
			yields++
			return origYield(ctx)
		}

		ctx, cancel := context.WithCancel(context.Background())
		processed := 0
		err := ForEachChunked(ctx, []int{0, 1, 2, 3, 4, 5}, 3, func(index int, _ int) error {
			processed++
			if index == 1 {
				cancel()
			}
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if processed != 2 {
			t.Fatalf("processed = %d, want 2", processed)
		}
		if yields != 0 {
			t.Fatalf("yields = %d, want 0", yields)
		}
	})

	t.Run("stops when cancelled during yield between chunks", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		yields := 0
		yieldImpl = func(c context.Context) error {
			yields++
			cancel()
			return c.Err()
		}

		processed := 0
		err := ForEachChunked(ctx, []int{0, 1, 2, 3, 4, 5}, 2, func(int, int) error {
			processed++
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if processed != 2 {
			t.Fatalf("processed = %d, want 2", processed)
		}
		if yields != 1 {
			t.Fatalf("yields = %d, want 1", yields)
		}
	})
}
