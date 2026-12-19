package validate_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

func TestBugfixIssue19FloatAdapterRejectsNonFinite(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "NaN", input: "NaN"},
		{name: "lowercase nan", input: "nan"},
		{name: "Inf", input: "Inf"},
		{name: "plus Inf", input: "+Inf"},
		{name: "minus Inf", input: "-Inf"},
		{name: "infinity word", input: "infinity"},
	}
	equal := func(a, b profileForm) bool {
		return a.Age == b.Age && a.Score == b.Score && a.Email == b.Email
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := rx.NewRootContext(context.Background())
			defer root.Dispose()
			f := validate.NewTypedFormEqual(ctx, profileForm{Score: 4.5}, equal)
			score := validate.RegisterField(f, "score", profileScoreLens)
			adapter := validate.FloatFieldAdapter(score)

			adapter.Value().Set(tc.input)
			if got := f.Peek().Score; got != 4.5 {
				t.Fatalf("stored Score after %q: got %v, want 4.5", tc.input, got)
			}
			if got := adapter.Error().Peek(); got == "" {
				t.Fatalf("adapter Error after %q: got empty, want a parse error", tc.input)
			}
		})
	}
}
