package validate_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// rpcFieldErrors mimics an RPC error that reports per-field messages through
// the structural FieldErrors method, without importing rpc.
type rpcFieldErrors map[string]string

func (e rpcFieldErrors) Error() string                  { return "rpc failed" }
func (e rpcFieldErrors) FieldErrors() map[string]string { return e }

func TestTypedFormApplyRPCError(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		wantEmail string
	}{
		{"maps a field error onto the registered field", rpcFieldErrors{"email": "email taken"}, "email taken"},
		{"ignores fields that are not registered", rpcFieldErrors{"missing": "nope"}, ""},
		{"ignores an error without FieldErrors", errors.New("plain"), ""},
		{"ignores a nil error", nil, ""},
		{"ignores an empty field map", rpcFieldErrors{}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()
			f := validate.NewTypedForm(ctx, profileForm{})
			email := validate.RegisterField(f, "email", profileEmailLens)
			f.ApplyRPCError(tc.err)
			if got := email.Error(rx.Untracked()); got != tc.wantEmail {
				t.Fatalf("email error = %q, want %q", got, tc.wantEmail)
			}
		})
	}

	t.Run("nil form does not panic", func(t *testing.T) {
		var f *validate.TypedForm[profileForm]
		f.ApplyRPCError(rpcFieldErrors{"email": "x"})
	})
}

func TestTypedFormSubmitErrorReportsSubmitFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, root := rx.NewRootContext(context.Background())
		defer root.Dispose()
		f := validate.NewTypedForm(ctx, profileForm{})
		submit := f.Submit(ctx, func(context.Context, profileForm) error {
			return errors.New("server said no")
		})
		submit()
		synctest.Wait()
		if got := f.SubmitError(rx.Untracked()); got != "server said no" {
			t.Fatalf("SubmitError = %q, want %q", got, "server said no")
		}

		var nilForm *validate.TypedForm[profileForm]
		if got := nilForm.SubmitError(rx.Untracked()); got != "" {
			t.Fatalf("nil form SubmitError = %q, want empty", got)
		}
	})
}

func TestTypedFormValueAndStoreReads(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	f := validate.NewTypedForm(ctx, profileForm{Email: "a@b.c", Age: 30})
	if got := f.Value(rx.Untracked()).Age; got != 30 {
		t.Fatalf("Value().Age = %d, want 30", got)
	}
	if got := f.Peek().Email; got != "a@b.c" {
		t.Fatalf("Peek().Email = %q, want a@b.c", got)
	}
	if got := f.Store().Peek().Age; got != 30 {
		t.Fatalf("Store().Peek().Age = %d, want 30", got)
	}

	var nilForm *validate.TypedForm[profileForm]
	if got := nilForm.Value(rx.Untracked()); got.Age != 0 || got.Email != "" {
		t.Fatalf("nil form Value = %+v, want zero", got)
	}
	if got := nilForm.Peek(); got.Age != 0 {
		t.Fatalf("nil form Peek = %+v, want zero", got)
	}
	if nilForm.Store() != nil {
		t.Fatal("nil form Store() != nil")
	}
}

func TestTypedFieldGetSetAndIdentity(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	f := validate.NewTypedForm(ctx, profileForm{Age: 25})
	age := validate.RegisterField(f, "age", profileAgeLens,
		validate.Range(18, 120, "age must be 18-120"))

	if got := age.Name(); got != "age" {
		t.Fatalf("Name() = %q, want age", got)
	}
	if age.IsNil() {
		t.Fatal("IsNil() on registered field = true, want false")
	}
	if got := age.Get(rx.Untracked()); got != 25 {
		t.Fatalf("Get() = %d, want 25", got)
	}
	if got := age.Peek(); got != 25 {
		t.Fatalf("Peek() = %d, want 25", got)
	}
	age.Set(40)
	if got := age.Get(rx.Untracked()); got != 40 || f.Peek().Age != 40 {
		t.Fatalf("after Set(40): field = %d, form = %d, want 40/40", got, f.Peek().Age)
	}
	if id := age.ErrorID(); id == "" || id != age.ErrorID() {
		t.Fatalf("ErrorID() = %q, want a stable non-empty id", id)
	}
	if age.IsTouched(rx.Untracked()) {
		t.Fatal("IsTouched before MarkTouched = true, want false")
	}
	age.MarkTouched()
	if !age.IsTouched(rx.Untracked()) {
		t.Fatal("IsTouched after MarkTouched = false, want true")
	}
	age.Set(5)
	if got := age.Error(rx.Untracked()); got != "age must be 18-120" {
		t.Fatalf("Error() after Set(5) = %q, want range message", got)
	}

	var nilField *validate.TypedField[profileForm, int]
	if !nilField.IsNil() {
		t.Fatal("IsNil() on nil field = false, want true")
	}
}

func TestStringFieldAdapterParsesAndReportsErrors(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	f := validate.NewTypedForm(ctx, profileForm{Age: 25})
	age := validate.RegisterField(f, "age", profileAgeLens,
		validate.Range(18, 120, "age must be 18-120"))
	a := validate.IntFieldAdapter(age)

	if a.IsNil() {
		t.Fatal("IsNil() on adapter = true, want false")
	}
	a.Set("30")
	if got := f.Peek().Age; got != 30 {
		t.Fatalf("form age after Set(\"30\") = %d, want 30", got)
	}
	if got := a.Peek(); got != "30" {
		t.Fatalf("Peek() = %q, want 30", got)
	}
	if got := a.Get(rx.Untracked()); got != "30" {
		t.Fatalf("Get() = %q, want 30", got)
	}

	a.MarkTouched()
	if !a.IsTouched(rx.Untracked()) {
		t.Fatal("IsTouched after MarkTouched = false, want true")
	}

	a.Set("abc")
	if got := a.Error(rx.Untracked()); got == "" {
		t.Fatal("Error() after unparsable input = empty, want parse message")
	}
	if got := f.Peek().Age; got != 30 {
		t.Fatalf("form age after unparsable input = %d, want unchanged 30", got)
	}

	a.Set("5")
	if got := a.Error(rx.Untracked()); got != "age must be 18-120" {
		t.Fatalf("Error() after out-of-range input = %q, want range message", got)
	}

	if a.ErrorID() == "" {
		t.Fatal("ErrorID() = empty, want stable id")
	}

	var nilAdapter *validate.StringFieldAdapter[profileForm, int]
	if !nilAdapter.IsNil() {
		t.Fatal("IsNil() on nil adapter = false, want true")
	}
	if nilAdapter.Get(rx.Untracked()) != "" || nilAdapter.Peek() != "" || nilAdapter.Error(rx.Untracked()) != "" {
		t.Fatal("nil adapter reads are not empty")
	}
	if nilAdapter.IsTouched(rx.Untracked()) || nilAdapter.ErrorID() != "" {
		t.Fatal("nil adapter touched or id is not zero")
	}
	nilAdapter.Set("1")
	nilAdapter.MarkTouched()
}
