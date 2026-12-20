package validate_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

func TestIssue82AdapterCorrectionClearsParseErrorBeforeTouch(t *testing.T) {
	tests := []struct {
		name    string
		adapter func(*validate.TypedField[profileForm, int]) *validate.StringFieldAdapter[profileForm, int]
	}{
		{name: "numeric", adapter: validate.IntFieldAdapter[profileForm]},
		{name: "custom", adapter: func(field *validate.TypedField[profileForm, int]) *validate.StringFieldAdapter[profileForm, int] {
			return field.StringAdapter(strconv.Atoi, strconv.Itoa)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()
			form := validate.NewTypedForm(ctx, profileForm{Age: 25})
			field := validate.RegisterField(form, "age", profileAgeLens)
			adapter := tc.adapter(field)

			adapter.Set("-")
			if got := form.Peek().Age; got != 25 {
				t.Fatalf("Age after invalid edit: got %v, want 25", got)
			}
			if got := adapter.Error(rx.Untracked()); got == "" {
				t.Fatal("Error after invalid edit: got empty, want parse error")
			}
			adapter.Set("25")
			if got := adapter.Error(rx.Untracked()); got != "" {
				t.Fatalf("Error after correction: got %q, want empty", got)
			}
			if adapter.IsTouched(rx.Untracked()) {
				t.Fatal("IsTouched after correction: got true, want false")
			}
			adapter.Set("-")
			if got := adapter.Error(rx.Untracked()); got == "" {
				t.Fatal("Error after second invalid edit: got empty, want parse error")
			}
			form.Reset()
			if got := adapter.Error(rx.Untracked()); got != "" {
				t.Fatalf("Error after reset: got %q, want empty", got)
			}
			if got := adapter.Peek(); got != "25" {
				t.Fatalf("adapter text after reset: got %q, want 25", got)
			}
		})
	}
}
