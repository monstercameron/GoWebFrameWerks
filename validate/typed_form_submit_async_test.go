package validate_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/jsutil"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// The handler runs fn on its own goroutine, so these tests wait for it with
// synctest.Wait rather than sleeping.

func TestTypedFormSubmitFnRunsOutsideEventDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		scoped := jsutil.WithDispatchScope(ctx)
		exit := jsutil.EnterEventDispatch(scoped)
		if !jsutil.InEventDispatch(scoped) {
			t.Fatal("handler context not in event dispatch, want true")
		}
		f := validate.NewTypedForm(scoped, profileForm{})

		ran := make(chan bool, 1)
		submit := f.Submit(scoped, func(fctx context.Context, _ profileForm) error {
			ran <- jsutil.InEventDispatch(fctx)
			return nil
		})
		submit()
		inDispatch := <-ran
		exit()
		synctest.Wait()
		if inDispatch {
			t.Fatal("fn context InEventDispatch = true, want false")
		}
	})
}

func TestTypedFormSubmittingTrueWhileFnBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		f := validate.NewTypedForm(ctx, profileForm{})

		entered := make(chan struct{})
		release := make(chan struct{})
		submit := f.Submit(ctx, func(_ context.Context, _ profileForm) error {
			close(entered)
			<-release
			return nil
		})
		submit()
		<-entered
		if !f.IsSubmitting(rx.Untracked()) {
			t.Fatal("Submitting() = false while fn is blocked, want true")
		}
		close(release)
		synctest.Wait()
		if f.IsSubmitting(rx.Untracked()) {
			t.Fatal("Submitting() = true after fn returned, want false")
		}
	})
}

func TestTypedFormDuplicateHandlerCallsRunFnOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		f := validate.NewTypedForm(ctx, profileForm{})

		var runs atomic.Int32
		entered := make(chan struct{})
		release := make(chan struct{})
		submit := f.Submit(ctx, func(_ context.Context, _ profileForm) error {
			if runs.Add(1) == 1 {
				close(entered)
				<-release
			}
			return nil
		})
		submit()
		<-entered
		submit()
		submit()
		close(release)
		synctest.Wait()
		if got := runs.Load(); got != 1 {
			t.Fatalf("fn ran %d times while in flight, want 1", got)
		}

		// Once the first run has finished the guard is released again.
		submit()
		synctest.Wait()
		if got := runs.Load(); got != 2 {
			t.Fatalf("fn ran %d times after the guard reset, want 2", got)
		}
	})
}

func TestTypedFormSubmitCancelsFnContext(t *testing.T) {
	tests := []struct {
		name      string
		submitCtx func(rootCtx context.Context) (context.Context, context.CancelFunc)
		stop      func(root *rx.Owner, cancel context.CancelFunc)
	}{
		{
			name: "cancelling the context passed to Submit",
			submitCtx: func(rootCtx context.Context) (context.Context, context.CancelFunc) {
				return context.WithCancel(rootCtx)
			},
			stop: func(_ *rx.Owner, cancel context.CancelFunc) { cancel() },
		},
		{
			name: "disposing the form owner",
			submitCtx: func(context.Context) (context.Context, context.CancelFunc) {
				return context.WithCancel(context.Background())
			},
			stop: func(root *rx.Owner, _ context.CancelFunc) { root.Dispose() },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rootCtx, root := rx.NewRootContext(context.Background())
				defer root.Dispose()
				subCtx, subCancel := tc.submitCtx(rootCtx)
				defer subCancel()
				f := validate.NewTypedForm(rootCtx, profileForm{})

				entered := make(chan context.Context, 1)
				submit := f.Submit(subCtx, func(fctx context.Context, _ profileForm) error {
					entered <- fctx
					<-fctx.Done()
					return nil
				})
				submit()
				fctx := <-entered
				tc.stop(root, subCancel)
				synctest.Wait()
				if err := fctx.Err(); err == nil {
					t.Fatal("fn context not cancelled, want cancelled")
				}
			})
		})
	}
}

func TestTypedFormSubmitPanicResetsStateAndReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		f := validate.NewTypedForm(ctx, profileForm{})

		f.Submit(ctx, func(_ context.Context, _ profileForm) error {
			panic("boom")
		})()
		synctest.Wait()
		if f.IsSubmitting(rx.Untracked()) {
			t.Fatal("Submitting() = true after panic, want false")
		}
		if got := f.SubmitError(rx.Untracked()); !strings.Contains(got, string(errcode.ConcPanic)) {
			t.Fatalf("SubmitError() = %q, want it to carry %s", got, errcode.ConcPanic)
		}

		var ran bool
		f.Submit(ctx, func(_ context.Context, _ profileForm) error {
			ran = true
			return nil
		})()
		synctest.Wait()
		if !ran {
			t.Fatal("submit after panic did not run fn, want it to run")
		}
		if got := f.SubmitError(rx.Untracked()); got != "" {
			t.Fatalf("SubmitError() = %q after a clean submit, want empty", got)
		}
	})
}

func TestTypedFormSubmitAppliesRPCFieldError(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		wantEmail string
		wantGen   string
	}{
		{"field error lands on the field", rpcFieldErrors{"email": "email taken"}, "email taken", ""},
		{"plain error lands in SubmitError", errors.New("offline"), "", "offline"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, root := rx.NewRootContext(context.Background())
				defer root.Dispose()
				f := validate.NewTypedForm(ctx, profileForm{})
				email := validate.RegisterField(f, "email", profileEmailLens)

				f.Submit(ctx, func(_ context.Context, _ profileForm) error {
					return tc.err
				})()
				synctest.Wait()
				if got := email.Error(rx.Untracked()); got != tc.wantEmail {
					t.Fatalf("email Error() = %q, want %q", got, tc.wantEmail)
				}
				if got := f.SubmitError(rx.Untracked()); got != tc.wantGen {
					t.Fatalf("SubmitError() = %q, want %q", got, tc.wantGen)
				}
			})
		})
	}
}

func TestTypedFormSubmitStringPanicKeepsMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		f := validate.NewTypedForm(ctx, profileForm{})

		f.Submit(ctx, func(_ context.Context, _ profileForm) error {
			panic("boom")
		})()
		synctest.Wait()
		if got := f.SubmitError(rx.Untracked()); !strings.Contains(got, "boom") {
			t.Fatalf("SubmitError() = %q, want it to contain %q", got, "boom")
		}
	})
}
