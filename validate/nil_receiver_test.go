package validate_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// Nil typed fields and forms are safe to call: reads return zero values and
// writes are no-ops. A form that is not yet wired into a view must not panic.
func TestNilTypedFieldAndFormAreSafe(t *testing.T) {
	var tf *validate.TypedField[profileForm, string]
	if got := tf.Name(); got != "" {
		t.Fatalf("nil field Name() = %q, want empty", got)
	}
	if got := tf.ErrorID(); got != "" {
		t.Fatalf("nil field ErrorID() = %q, want empty", got)
	}
	if got := tf.Get(rx.Untracked()); got != "" {
		t.Fatalf("nil field Get() = %q, want empty", got)
	}
	if got := tf.Peek(); got != "" {
		t.Fatalf("nil field Peek() = %q, want empty", got)
	}
	if got := tf.Error(rx.Untracked()); got != "" {
		t.Fatalf("nil field Error() = %q, want empty", got)
	}
	if tf.IsTouched(rx.Untracked()) {
		t.Fatal("nil field IsTouched() = true, want false")
	}
	if !tf.Validate() {
		t.Fatal("nil field Validate() = false, want true (nothing to fail)")
	}
	tf.Set("x")
	tf.MarkTouched()

	var f *validate.TypedForm[profileForm]
	f.Reset()
	ran := false
	submit := f.Submit(context.Background(), func(context.Context, profileForm) error {
		ran = true
		return nil
	})
	submit()
	if ran {
		t.Fatal("nil form Submit ran its callback, want no-op")
	}
}
