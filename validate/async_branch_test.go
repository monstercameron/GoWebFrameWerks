package validate_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// awaitSignal blocks until read reports true. rx.WatchSync runs the predicate
// immediately and again on every change of the signals it reads, so the wait is
// driven by the state change itself rather than by polling. The timeout only
// bounds a hung test; it is not a wait for the check to finish.
func awaitSignal(t *testing.T, desc string, read func(*rx.Track) bool) {
	t.Helper()
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	done := make(chan struct{}, 1)
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if read(tr) {
			select {
			case done <- struct{}{}:
			default:
			}
		}
	})
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", desc)
	}
}

// newAsyncValidatorCtx returns a validator bound to a root owner that is
// disposed when the test ends.
func newAsyncValidatorCtx(t *testing.T, debounce time.Duration) *validate.AsyncValidator {
	t.Helper()
	ctx, root := rx.NewRootContext(context.Background())
	t.Cleanup(root.Dispose)
	v := validate.NewAsyncValidator(ctx, debounce)
	t.Cleanup(v.Close)
	return v
}

func TestAsyncValidatorPublishesRuleResult(t *testing.T) {
	tests := []struct {
		name, value, want string
	}{
		{"taken value reports the rule message", "bob", "taken"},
		{"free value reports no error", "alice", ""},
	}
	rule := func(_ context.Context, v string) string {
		if v == "bob" {
			return "taken"
		}
		return ""
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := newAsyncValidatorCtx(t, 0)
			v.Register("name", rule)
			v.Check("name", tc.value)
			awaitSignal(t, "check to finish", func(tr *rx.Track) bool {
				return !v.IsAnyValidating(tr)
			})
			if got := v.FieldError(rx.Untracked(), "name"); got != tc.want {
				t.Fatalf("FieldError = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAsyncValidatorRegistrationAndNoOpChecks(t *testing.T) {
	var calls atomic.Int32
	rule := func(context.Context, string) string {
		calls.Add(1)
		return ""
	}
	v := newAsyncValidatorCtx(t, 0)
	if v.HasRule("name") {
		t.Fatal("HasRule before Register = true, want false")
	}
	v.Check("name", "x") // unregistered field: must not run the rule
	v.Check("", "x")     // empty field name: must not run the rule
	if got := calls.Load(); got != 0 {
		t.Fatalf("rule calls for unregistered field = %d, want 0", got)
	}

	v.Register("name", rule)
	if !v.HasRule("name") {
		t.Fatal("HasRule after Register = false, want true")
	}
	v.RegisterWithDebounce("email", time.Millisecond, rule)
	if !v.HasRule("email") {
		t.Fatal("HasRule after RegisterWithDebounce = false, want true")
	}
	if v.HasRule("") {
		t.Fatal("HasRule(\"\") = true, want false")
	}

	var nilV *validate.AsyncValidator
	nilV.Check("name", "x")
	nilV.Cancel("name")
	nilV.CancelAll()
	nilV.Close()
	if nilV.IsAnyValidating(rx.Untracked()) || nilV.FieldError(rx.Untracked(), "name") != "" {
		t.Fatal("nil AsyncValidator reports state, want none")
	}
}

func TestAsyncValidatorCancelDropsStaleResult(t *testing.T) {
	release := make(chan struct{})
	finished := make(chan struct{})
	v := newAsyncValidatorCtx(t, 0)
	v.Register("name", func(_ context.Context, _ string) string {
		defer close(finished)
		<-release
		return "late result"
	})
	v.Check("name", "bob")
	awaitSignal(t, "check to be pending", func(tr *rx.Track) bool {
		return v.IsAnyValidating(tr)
	})

	v.Cancel("name")
	awaitSignal(t, "cancelled check to clear validating", func(tr *rx.Track) bool {
		return !v.IsAnyValidating(tr)
	})
	close(release)
	<-finished
	if got := v.FieldError(rx.Untracked(), "name"); got != "" {
		t.Fatalf("FieldError after Cancel = %q, want empty (stale result dropped)", got)
	}
}

func TestAsyncValidatorCancelAllAndClose(t *testing.T) {
	tests := []struct {
		name  string
		stop  func(v *validate.AsyncValidator)
		after string
	}{
		{"CancelAll clears every pending field", func(v *validate.AsyncValidator) { v.CancelAll() }, "cancelled"},
		{"Close cancels pending checks", func(v *validate.AsyncValidator) { v.Close() }, "closed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := newAsyncValidatorCtx(t, 0)
			// The rule blocks until its context is cancelled, so the check stays
			// pending until CancelAll or Close stops it.
			block := func(ctx context.Context, _ string) string {
				<-ctx.Done()
				return ""
			}
			v.Register("a", block)
			v.Register("b", block)
			v.Check("a", "1")
			v.Check("b", "2")
			awaitSignal(t, "both checks pending", func(tr *rx.Track) bool {
				return v.IsAnyValidating(tr)
			})

			tc.stop(v)
			awaitSignal(t, "pending checks to clear", func(tr *rx.Track) bool {
				return !v.IsAnyValidating(tr)
			})
		})
	}
}

func TestAsyncValidatorCheckAfterCloseIsIgnored(t *testing.T) {
	var calls atomic.Int32
	v := newAsyncValidatorCtx(t, 0)
	v.Register("name", func(context.Context, string) string {
		calls.Add(1)
		return "should not run"
	})
	v.Close()
	v.Check("name", "bob")
	if got := calls.Load(); got != 0 {
		t.Fatalf("rule calls after Close = %d, want 0", got)
	}
	if v.IsAnyValidating(rx.Untracked()) {
		t.Fatal("IsAnyValidating after Close = true, want false")
	}
}

func TestAsyncValidatorRulePanicFailsClosed(t *testing.T) {
	v := newAsyncValidatorCtx(t, 0)
	v.Register("name", func(context.Context, string) string { panic("rule bug") })
	v.Check("name", "bob")
	awaitSignal(t, "panicking check to finish", func(tr *rx.Track) bool {
		return !v.IsAnyValidating(tr)
	})
	got := v.FieldError(rx.Untracked(), "name")
	if !strings.Contains(got, "async rule panicked") {
		t.Fatalf("FieldError after rule panic = %q, want the coded panic message", got)
	}
}

func TestFormAsyncRuleLifecycle(t *testing.T) {
	taken := func(_ context.Context, v string) string {
		if v == "bob" {
			return "taken"
		}
		return ""
	}
	form := bugfixIssue19AccountForm(taken)
	form.SetField("name", "bob")
	awaitSignal(t, "form async check to finish", func(tr *rx.Track) bool {
		return !form.IsAnyValidating(tr)
	})
	if got := form.FieldError(rx.Untracked(), "name"); got != "taken" {
		t.Fatalf("FieldError after SetField(bob) = %q, want taken", got)
	}

	// ValidateFieldAsync re-runs the check on the current value.
	form.ValidateFieldAsync("name")
	awaitSignal(t, "re-run check to finish", func(tr *rx.Track) bool {
		return !form.IsValidating(tr, "name")
	})
	if got := form.FieldError(rx.Untracked(), "name"); got != "taken" {
		t.Fatalf("FieldError after ValidateFieldAsync = %q, want taken", got)
	}
}
