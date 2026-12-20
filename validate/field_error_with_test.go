package validate_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

// TestFieldErrorWithResolvesAtDisplayTime covers issue #40: rule messages are
// stored as keys and translated when read, so a locale switch updates the
// displayed message without validating the field again.
func TestFieldErrorWithResolvesAtDisplayTime(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type account struct{ Name string }
	schema := validate.NewSchema(
		validate.Field("name", func(a account) string { return a.Name }, validate.Required("form.required")),
	)
	form := validate.NewForm(ctx, account{}, schema)
	form.Validate()

	locale := rx.New("en")
	catalog := map[string]map[string]string{
		"en": {"form.required": "Name is required"},
		"es": {"form.required": "El nombre es obligatorio"},
	}
	resolve := func(t *rx.Track, key string) string {
		return catalog[locale.Get(t)][key]
	}

	var shown string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		shown = form.FieldErrorWith(tr, "name", resolve)
	})

	tests := []struct {
		name string
		lang string
		want string
	}{
		{name: "initial english message", lang: "en", want: "Name is required"},
		{name: "live switch to spanish", lang: "es", want: "El nombre es obligatorio"},
		{name: "switch back to english", lang: "en", want: "Name is required"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			locale.Set(tc.lang)
			if shown != tc.want {
				t.Fatalf("displayed message: got %q, want %q", shown, tc.want)
			}
		})
	}

	t.Run("nil resolver returns stored key", func(t *testing.T) {
		if got := form.FieldErrorWith(rx.Untracked(), "name", nil); got != "form.required" {
			t.Fatalf("got %q, want %q", got, "form.required")
		}
	})

	t.Run("valid field has no message", func(t *testing.T) {
		form.SetField("name", "Ada")
		form.Validate()
		if got := form.FieldErrorWith(rx.Untracked(), "name", resolve); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})
}
