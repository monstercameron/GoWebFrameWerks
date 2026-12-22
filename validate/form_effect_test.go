package validate

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
)

type effectRecord struct{ Name, Mail string }

type effectErrors map[string]string

func (e effectErrors) Error() string                  { return "fields" }
func (e effectErrors) FieldErrors() map[string]string { return e }

// returns fails the test when fn does not come back, which a form method that
// holds its lock while effects run would not.
func returns(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s never returned", what)
	}
}

func TestTypedFormMethodsWithEffectThatValidates(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	form := NewTypedFormEqual(ctx, effectRecord{Name: "Ann"}, func(a, b effectRecord) bool { return a == b })
	name := RegisterField(form, "name", rx.NewLens(
		func(r effectRecord) string { return r.Name },
		func(r *effectRecord, v string) { r.Name = v },
	), func(v string) string {
		if v == "" {
			return "required"
		}
		return ""
	})
	runs := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		form.Value(tr)
		name.Error(tr)
		runs++
		form.Validate()
	})

	returns(t, "Store().Set", func() { form.Store().Set(effectRecord{}) })
	if form.IsValid(rx.Untracked()) || name.Error(rx.Untracked()) != "required" {
		t.Fatalf("empty name: valid %v, error %q", form.IsValid(rx.Untracked()), name.Error(rx.Untracked()))
	}
	before := runs
	returns(t, "Reset", form.Reset)
	if runs == before {
		t.Error("Reset did not run the effect")
	}
	if got := form.Peek(); got.Name != "Ann" || form.IsDirty(rx.Untracked()) || !form.IsValid(rx.Untracked()) || name.Error(rx.Untracked()) != "" {
		t.Errorf("after Reset: %+v, dirty %v, valid %v, error %q", got, form.IsDirty(rx.Untracked()), form.IsValid(rx.Untracked()), name.Error(rx.Untracked()))
	}
	returns(t, "ApplyRPCError", func() { form.ApplyRPCError(effectErrors{"name": "taken"}) })
	returns(t, "Validate", func() { form.Validate() })
}

func TestFormMethodsWithEffectThatValidates(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()
	form := NewForm(ctx, effectRecord{}, nil)
	form.AddCrossRule("name", func(v string, _ func(string) string) string {
		if v == "" {
			return "required"
		}
		return ""
	})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		form.FieldValue(tr, "name")
		form.FieldError(tr, "name")
		form.IsFieldTouched(tr, "name")
		form.Validate()
	})
	if form.IsValid(rx.Untracked()) {
		t.Fatal("an empty name should not be valid")
	}
	returns(t, "SetField", func() { form.SetField("name", "Ann") })
	if !form.IsValid(rx.Untracked()) {
		t.Error("SetField did not run the effect")
	}
	returns(t, "TouchField", func() { form.TouchField("name") })
	returns(t, "ApplyRPCError", func() { form.ApplyRPCError(effectErrors{"name": "taken"}) })
	returns(t, "Validate", func() { form.Validate() })
	returns(t, "Reset", form.Reset)
	if got := form.FieldValue(rx.Untracked(), "name"); got != "" {
		t.Errorf("after Reset name = %q", got)
	}
}
