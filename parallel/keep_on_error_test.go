package parallel

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestTaskResourceKeepOnError checks that a kept result belongs to the current
// input: a failed Refetch keeps it, a failed run for a new input drops it.
func TestTaskResourceKeepOnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, owner := rx.NewRootContext(context.Background())
		defer func() {
			owner.Dispose()
			synctest.Wait()
		}()
		errRun := errors.New("run failed")
		fail := false
		ctx = WithTaskInterceptor(ctx, func(_ context.Context, _ string, in any) (any, error, bool) {
			if fail {
				return nil, errRun, true
			}
			return in.([]int)[0] * 2, nil, true
		})
		// A slice input: In does not have to be comparable.
		task := Define(NewRegistry(), "keep.double", func(_ context.Context, xs []int) (int, error) { return xs[0], nil })
		in := rx.New(3)
		res := task.Resource(ctx, func(t *rx.Track) []int { return []int{in.Get(t)} }, rx.WithKeepOnError[int]())
		check := func(step string, want int, wantOK bool, wantErr error) {
			t.Helper()
			synctest.Wait()
			v, ok := res.Data(rx.Untracked())
			if err := res.Err(rx.Untracked()); v != want || ok != wantOK || !errors.Is(err, wantErr) {
				t.Fatalf("%s: got (%d, %v, %v), want (%d, %v, %v)", step, v, ok, err, want, wantOK, wantErr)
			}
		}
		check("loaded", 6, true, nil)
		fail = true
		res.Refetch()
		check("refetch failed", 6, true, errRun)
		in.Set(4)
		check("new input failed", 0, false, errRun)
		fail = false
		res.Refetch()
		check("recovered", 8, true, nil)
	})
}
