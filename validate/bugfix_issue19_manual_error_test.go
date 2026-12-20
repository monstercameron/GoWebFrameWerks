package validate_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// TestTypedFormValidateKeepsManualError covers #19: an error set by hand with
// TypedField.SetError (for example a server rejection) survives Form.Validate
// until the field's value changes, and Validate reports the form invalid while
// it stands.
func TestTypedFormValidateKeepsManualError(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()
	f := validate.NewTypedForm(ctx, profileForm{Email: "a@b.c", Age: 25})
	email := validate.RegisterField(f, "email", profileEmailLens, validate.Required("required"))

	email.SetError("server says no")
	if ok := f.Validate(); ok {
		t.Fatal("Validate() = true with a hand-set field error, want false")
	}
	if got := email.Error(rx.Untracked()); got != "server says no" {
		t.Fatalf("Error() after Validate = %q, want hand-set message kept", got)
	}

	email.Set("changed@x.y")
	if got := email.Error(rx.Untracked()); got != "" {
		t.Fatalf("Error() after the field changed = %q, want rules to clear it", got)
	}
	if ok := f.Validate(); !ok {
		t.Fatal("Validate() = false after the field changed to a valid value, want true")
	}
}
