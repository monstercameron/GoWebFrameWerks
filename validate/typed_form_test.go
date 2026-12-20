package validate_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

type profileForm struct {
	Email string
	Age   int
	Score float64
	Tags  []string // non-comparable field ensures T any works out of the box
}

var (
	profileEmailLens = rx.NewLens(
		func(p profileForm) string { return p.Email },
		func(p *profileForm, v string) { p.Email = v },
	)
	profileAgeLens = rx.NewLens(
		func(p profileForm) int { return p.Age },
		func(p *profileForm, v int) { p.Age = v },
	)
	profileScoreLens = rx.NewLens(
		func(p profileForm) float64 { return p.Score },
		func(p *profileForm, v float64) { p.Score = v },
	)
	profileTagsLens = rx.NewLens(
		func(p profileForm) []string { return p.Tags },
		func(p *profileForm, v []string) { p.Tags = v },
	)
)

func TestTypedFormLifecycleAndLensSync(t *testing.T) {
	ctx := context.Background()
	initial := profileForm{Email: "", Age: 25, Score: 1.5, Tags: []string{"go"}}
	f := validate.NewTypedForm(ctx, initial)

	email := validate.RegisterField(f, "email", profileEmailLens,
		validate.Required("email required"),
		validate.Email("invalid email"),
	)
	age := validate.RegisterField(f, "age", profileAgeLens,
		validate.Range(18, 120, "age must be 18-120"),
	)
	tags := validate.RegisterField(f, "tags", profileTagsLens,
		validate.Custom(func(v []string) string {
			if len(v) == 0 {
				return "at least one tag"
			}
			return ""
		}),
	)

	if f.IsDirty(rx.Untracked()) {
		t.Fatal("Dirty() = true initially, want false")
	}
	if !f.IsValid(rx.Untracked()) {
		t.Fatal("Valid() = false initially, want true")
	}
	if f.IsSubmitting(rx.Untracked()) {
		t.Fatal("Submitting() = true initially, want false")
	}
	if got := email.ErrorID(); got != "fw-err-email" {
		t.Fatalf("ErrorID() = %q, want %q", got, "fw-err-email")
	}
	if got := email.Name(); got != "email" {
		t.Fatalf("Name() = %q, want %q", got, "email")
	}

	// Untouched edits update the typed struct and Dirty(), without premature errors.
	email.Set("bad")
	if got := f.Peek().Email; got != "bad" {
		t.Fatalf("Store Email = %q, want %q", got, "bad")
	}
	if !f.IsDirty(rx.Untracked()) {
		t.Fatal("Dirty() = false after edit, want true")
	}
	if got := email.Error(rx.Untracked()); got != "" {
		t.Fatalf("Error() = %q before touch, want empty", got)
	}

	// Reverting back to initial clears Dirty().
	email.Set("")
	if f.IsDirty(rx.Untracked()) {
		t.Fatal("Dirty() = true after reverting to initial, want false")
	}

	// First touch validates immediately on blur.
	email.MarkTouched()
	if !email.IsTouched(rx.Untracked()) {
		t.Fatal("Touched() = false after MarkTouched, want true")
	}
	if got := email.Error(rx.Untracked()); got != "email required" {
		t.Fatalf("Error() = %q after blur, want %q", got, "email required")
	}
	if f.IsValid(rx.Untracked()) {
		t.Fatal("Valid() = true with field error, want false")
	}

	// Editing a touched field re-validates automatically.
	email.Set("not-email")
	if got := email.Error(rx.Untracked()); got != "invalid email" {
		t.Fatalf("Error() = %q, want %q", got, "invalid email")
	}
	email.Set("alice@example.com")
	if got := email.Error(rx.Untracked()); got != "" {
		t.Fatalf("Error() = %q after fix, want empty", got)
	}
	if !f.IsValid(rx.Untracked()) {
		t.Fatal("Valid() = false after fix, want true")
	}

	// Non-comparable slice field works cleanly with custom rules.
	tags.Set(nil)
	if !f.IsDirty(rx.Untracked()) {
		t.Fatal("Dirty() = false after slice edit, want true")
	}
	if f.Validate() {
		t.Fatal("Validate() = true with empty tags, want false")
	}
	if got := tags.Error(rx.Untracked()); got != "at least one tag" {
		t.Fatalf("tags Error() = %q, want %q", got, "at least one tag")
	}

	// Numeric field rule.
	age.Set(10)
	if age.Validate() {
		t.Fatal("age.Validate() = true for 10, want false")
	}
	if got := age.Error(rx.Untracked()); got != "age must be 18-120" {
		t.Fatalf("age Error() = %q, want %q", got, "age must be 18-120")
	}

	// Reset restores initial values and clears all form state.
	f.Reset()
	if got := f.Peek(); got.Email != "" || got.Age != 25 || len(got.Tags) != 1 || got.Tags[0] != "go" {
		t.Fatalf("Peek() after Reset = %+v, want initial %+v", got, initial)
	}
	if f.IsDirty(rx.Untracked()) {
		t.Fatal("Dirty() = true after Reset, want false")
	}
	if !f.IsValid(rx.Untracked()) {
		t.Fatal("Valid() = false after Reset, want true")
	}
	if email.IsTouched(rx.Untracked()) || email.Error(rx.Untracked()) != "" || age.Error(rx.Untracked()) != "" || tags.Error(rx.Untracked()) != "" {
		t.Fatal("expected all errors and touched flags cleared after Reset")
	}
}

func TestTypedFormSubmitRPCErrorAndPanicSafety(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		f := validate.NewTypedForm(ctx, profileForm{Age: 20})
		email := validate.RegisterField(f, "email", profileEmailLens,
			validate.Required("email required"),
			validate.Email("invalid email"),
		)

		var called int
		submitInvalid := f.Submit(ctx, func(_ context.Context, _ profileForm) error {
			called++
			return nil
		})
		submitInvalid()
		if called != 0 {
			t.Fatalf("fn called %d times on invalid form, want 0", called)
		}
		if !email.IsTouched(rx.Untracked()) {
			t.Fatal("expected Submit to mark fields touched")
		}
		if got := email.Error(rx.Untracked()); got != "email required" {
			t.Fatalf("email Error() = %q, want %q", got, "email required")
		}

		// Valid submit maps field-keyed RPC errors onto fields.
		email.Set("taken@example.com")
		var gotVal profileForm
		submitFieldErr := f.Submit(ctx, func(_ context.Context, v profileForm) error {
			gotVal = v
			if !f.IsSubmitting(rx.Untracked()) {
				t.Error("expected Submitting() == true inside fn")
			}
			return validate.Errors{"email": "email already taken"}
		})
		submitFieldErr()
		synctest.Wait()
		if gotVal.Email != "taken@example.com" || gotVal.Age != 20 {
			t.Fatalf("submitted value = %+v, want email=taken@example.com age=20", gotVal)
		}
		if f.IsSubmitting(rx.Untracked()) {
			t.Fatal("Submitting() = true after return, want false")
		}
		if got := email.Error(rx.Untracked()); got != "email already taken" {
			t.Fatalf("email Error() = %q, want %q", got, "email already taken")
		}
		if f.IsValid(rx.Untracked()) {
			t.Fatal("Valid() = true after RPC field error, want false")
		}
		if got := f.SubmitError(rx.Untracked()); got != "" {
			t.Fatalf("SubmitError() = %q when field error mapped, want empty", got)
		}

		// Non-field error lands in SubmitError().
		submitGenErr := f.Submit(ctx, func(_ context.Context, _ profileForm) error {
			return errors.New("network timeout")
		})
		submitGenErr()
		synctest.Wait()
		if got := f.SubmitError(rx.Untracked()); got != "network timeout" {
			t.Fatalf("SubmitError() = %q, want %q", got, "network timeout")
		}

		// Blur after RPC error must not wipe server error before user edits.
		email.SetError("server rejected")
		email.MarkTouched()
		if got := email.Error(rx.Untracked()); got != "server rejected" {
			t.Fatalf("email Error() = %q after blur, want server error preserved", got)
		}
		// A hand-set error holds the form invalid until the field changes, so the
		// next Submit runs fn only after the user edits the email.
		email.Set("retry@example.com")

		// Panic safety: Submitting() resets to false and subsequent submits work.
		f.Submit(ctx, func(_ context.Context, _ profileForm) error {
			panic("boom")
		})()
		synctest.Wait()
		if f.IsSubmitting(rx.Untracked()) {
			t.Fatal("Submitting() = true after panic, want false")
		}

		// Duplicate concurrent submits are ignored while in flight.
		started := make(chan struct{})
		release := make(chan struct{})
		var runs atomic.Int32
		submitSlow := f.Submit(ctx, func(_ context.Context, _ profileForm) error {
			if runs.Add(1) == 1 {
				close(started)
				<-release
			}
			return nil
		})
		submitSlow()
		<-started
		submitSlow() // must be ignored while first submit is in flight
		close(release)
		synctest.Wait()
		if got := runs.Load(); got != 1 {
			t.Fatalf("concurrent submits executed %d times, want 1", got)
		}
		if f.IsSubmitting(rx.Untracked()) {
			t.Fatal("Submitting() = true after slow submit finished, want false")
		}
	})
}

func TestTypedFormNumericAdaptersAndOwnerSync(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	f := validate.NewTypedFormEqual(ctx, profileForm{Age: 30, Score: 4.5}, func(a, b profileForm) bool {
		return a.Age == b.Age && a.Score == b.Score && a.Email == b.Email
	})
	age := validate.RegisterField(f, "age", profileAgeLens, validate.Range(18, 99, "age out of range"))
	score := validate.RegisterField(f, "score", profileScoreLens, validate.Range(0.0, 10.0, "score out of range"))

	ageAdapter := validate.IntFieldAdapter(age)
	scoreAdapter := validate.FloatFieldAdapter(score)

	if got := ageAdapter.Peek(); got != "30" {
		t.Fatalf("initial age adapter text = %q, want %q", got, "30")
	}
	if got := scoreAdapter.Peek(); got != "4.5" {
		t.Fatalf("initial score adapter text = %q, want %q", got, "4.5")
	}

	// Unparseable text keeps raw input, marks dirty, and blocks validation/submit.
	ageAdapter.Set("abc")
	if got := ageAdapter.Peek(); got != "abc" {
		t.Fatalf("age adapter raw text = %q, want %q", got, "abc")
	}
	if !f.IsDirty(rx.Untracked()) {
		t.Fatal("Dirty() = false on unparseable adapter input, want true")
	}
	if f.Validate() {
		t.Fatal("Validate() = true with unparseable age, want false")
	}
	if got := ageAdapter.Error(rx.Untracked()); got == "" {
		t.Fatal("expected parse error message for invalid int")
	}

	// Fixing text parses into typed store and clears parse error.
	ageAdapter.Set("42")
	if got := f.Peek().Age; got != 42 {
		t.Fatalf("Store Age = %d, want 42", got)
	}
	if !f.Validate() {
		t.Fatalf("Validate() = false after fixing age, err=%q", age.Error(rx.Untracked()))
	}

	// Direct store update syncs owner-scoped adapter and dirty state.
	f.Store().Update(func(p *profileForm) {
		p.Age = 50
		p.Score = 8.25
	})
	if got := ageAdapter.Peek(); got != "50" {
		t.Fatalf("age adapter after Store.Update = %q, want %q", got, "50")
	}
	if got := scoreAdapter.Peek(); got != "8.25" {
		t.Fatalf("score adapter after Store.Update = %q, want %q", got, "8.25")
	}

	// Float parse error and Reset restoration.
	scoreAdapter.Set("not-a-float")
	if f.Validate() {
		t.Fatal("Validate() = true with invalid float, want false")
	}
	f.Reset()
	if got := ageAdapter.Peek(); got != "30" {
		t.Fatalf("age adapter after Reset = %q, want %q", got, "30")
	}
	if got := scoreAdapter.Peek(); got != "4.5" {
		t.Fatalf("score adapter after Reset = %q, want %q", got, "4.5")
	}
	if f.IsDirty(rx.Untracked()) {
		t.Fatal("Dirty() = true after Reset, want false")
	}
	if !f.IsValid(rx.Untracked()) {
		t.Fatal("Valid() = false after Reset, want true")
	}
}
