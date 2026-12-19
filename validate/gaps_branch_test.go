package validate_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

func TestTypedFieldSetErrorAndFormReset(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	initial := profileForm{Email: "a@b.c", Age: 25}
	f := validate.NewTypedForm(ctx, initial)
	email := validate.RegisterField(f, "email", profileEmailLens)

	email.SetError("server says no")
	if got := email.Error(rx.Untracked()); got != "server says no" {
		t.Fatalf("Error() after SetError = %q, want server message", got)
	}

	email.Set("changed@x.y")
	f.Reset()
	if got := f.Peek().Email; got != initial.Email {
		t.Fatalf("Peek().Email after Reset = %q, want %q", got, initial.Email)
	}

	var nilField *validate.TypedField[profileForm, string]
	nilField.SetError("ignored") // must not panic
}

func TestAsyncValidatorRegisterReplacesRule(t *testing.T) {
	v := newAsyncValidatorCtx(t, 0)
	v.Register("name", func(context.Context, string) string { return "first" })
	v.Register("name", func(context.Context, string) string { return "second" })
	v.Check("name", "x")
	awaitSignal(t, "check to finish", func(tr *rx.Track) bool {
		return !v.IsAnyValidating(tr)
	})
	if got := v.FieldError(rx.Untracked(), "name"); got != "second" {
		t.Fatalf("FieldError = %q, want the replacement rule's %q", got, "second")
	}
	v.Cancel("unregistered") // unknown field: no-op, must not panic
}

func TestFormEqualsFieldCrossRule(t *testing.T) {
	type pair struct{ Password, Confirm string }
	tests := []struct {
		name      string
		password  string
		confirm   string
		wantValid bool
	}{
		{"matching values pass", "secret", "secret", true},
		{"mismatch fails with the message", "secret", "other", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			schema := validate.NewSchema(
				validate.Field("password", func(p pair) string { return p.Password }),
				validate.Field("confirm", func(p pair) string { return p.Confirm }),
			)
			form := validate.NewForm(context.Background(), pair{}, schema)
			form.EqualsField("confirm", "password", "passwords must match")
			form.SetField("password", tc.password)
			form.SetField("confirm", tc.confirm)
			if got := form.Validate(); got != tc.wantValid {
				t.Fatalf("Validate() = %v, want %v", got, tc.wantValid)
			}
			want := ""
			if !tc.wantValid {
				want = "passwords must match"
			}
			if got := form.FieldError(rx.Untracked(), "confirm"); got != want {
				t.Fatalf("FieldError(confirm) = %q, want %q", got, want)
			}
		})
	}
}
