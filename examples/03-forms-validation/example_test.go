//go:build !js || !wasm

package forms_test

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/a11y"
	forms "github.com/monstercameron/GoWebFrameWerks/examples/03-forms-validation"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestSSRMarkupAndTitle(t *testing.T) {
	a := forms.NewApp()
	res := testkit.RenderSSR(t, a, "/")

	if res.Status != 200 {
		t.Fatalf("got status %d, want 200", res.Status)
	}
	wantTitle := "Typed Forms & Validation | GoWebFrameWerks"
	if res.Title != wantTitle {
		t.Errorf("got title %q, want %q", res.Title, wantTitle)
	}
	for _, want := range []string{
		"Create Your Profile",
		"Full Name",
		"Email Address",
		"Password",
		"Age",
		"Role",
		"I accept the terms of service",
		`id="signup-name-1"`,
		`for="signup-name-1"`,
	} {
		if !strings.Contains(res.HTML, want) {
			t.Errorf("SSR HTML missing %q", want)
		}
	}

	// Verify zero-mismatch hydration round-trip.
	dom := testkit.RoundTripHydrate(t, a, "/")
	if dom.Title() != wantTitle {
		t.Errorf("hydrated title got %q, want %q", dom.Title(), wantTitle)
	}
}

func TestClientValidationAndBindings(t *testing.T) {
	var formRef *forms.SignupForm
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		formRef = forms.NewSignupForm(ctx)
		return formRef.View(ctx)
	})

	// Submit empty form to trigger Required / Custom validation errors.
	dom.ByTestID("signup-form").Submit()

	wantErrors := map[string]string{
		"error-name":     "name is required",
		"error-email":    "email is required",
		"error-password": "password is required",
		"error-role":     "role is required",
		"error-terms":    "you must accept the terms",
	}
	for id, want := range wantErrors {
		el := dom.ByTestID(id)
		if !el.Exists() {
			t.Errorf("expected %s to exist after invalid submit", id)
			continue
		}
		if got := el.Text(); got != want {
			t.Errorf("%s text got %q, want %q", id, got, want)
		}
	}

	if invalid, _ := dom.ByLabel("Full Name").Attr("aria-invalid"); invalid != "true" {
		t.Errorf("Full Name aria-invalid got %q, want %q", invalid, "true")
	}

	// Test Email, MinLen, and Range rules via input bindings.
	dom.ByLabel("Full Name").Input("A")
	dom.ByLabel("Email Address").Input("not-an-email")
	dom.ByLabel("Password").Input("short")
	dom.ByLabel("Age").Input("15")
	dom.ByTestID("signup-form").Submit()

	if got := dom.ByTestID("error-name").Text(); got != "name must be at least 2 characters" {
		t.Errorf("name MinLen error got %q", got)
	}
	if got := dom.ByTestID("error-email").Text(); got != "enter a valid email address" {
		t.Errorf("email format error got %q", got)
	}
	if got := dom.ByTestID("error-password").Text(); got != "password must be at least 8 characters" {
		t.Errorf("password MinLen error got %q", got)
	}
	if got := dom.ByTestID("error-age").Text(); got != "age must be between 18 and 120" {
		t.Errorf("age Range error got %q", got)
	}

	// Fill valid values using BindValue, BindSelect, and BindChecked.
	dom.ByLabel("Full Name").Input("Ada Lovelace")
	dom.ByLabel("Email Address").Input("ada@example.com")
	dom.ByLabel("Password").Input("analytical1843")
	dom.ByLabel("Age").Input("28")
	dom.ByLabel("Role").Change("developer")
	dom.ByLabel("I accept the terms of service").Check(true)
	dom.ByTestID("signup-form").Submit()

	for _, id := range []string{"error-name", "error-email", "error-password", "error-age", "error-role", "error-terms"} {
		if dom.ByTestID(id).Exists() {
			t.Errorf("expected %s to be cleared after valid submit, got %q", id, dom.ByTestID(id).Text())
		}
	}
	if got := dom.ByTestID("form-status").Text(); got != "Profile saved for Ada Lovelace." {
		t.Errorf("status got %q, want %q", got, "Profile saved for Ada Lovelace.")
	}
	data := formRef.Data()
	if data.Name != "Ada Lovelace" || data.Age != 28 || data.Role != "developer" || !data.Terms {
		t.Errorf("unexpected form Data(): %+v", data)
	}
}

func TestApplyRPCErrorBinding(t *testing.T) {
	var formRef *forms.SignupForm
	dom := testkit.Mount(t, func(ctx context.Context) h.Node {
		formRef = forms.NewSignupForm(ctx)
		return formRef.View(ctx)
	})

	// Trigger simulated server RPC conflict via Submit.
	dom.ByLabel("Full Name").Input("Grace Hopper")
	dom.ByLabel("Email Address").Input("taken@example.com")
	dom.ByLabel("Password").Input("compiler1952")
	dom.ByLabel("Age").Input("35")
	dom.ByLabel("Role").Change("developer")
	dom.ByLabel("I accept the terms of service").Check(true)
	dom.ByTestID("signup-form").Submit()

	if got := dom.ByTestID("error-email").Text(); got != "email is already registered" {
		t.Errorf("server email error got %q, want %q", got, "email is already registered")
	}

	// Also verify direct ApplyRPCError with a structural FieldErrors() error.
	formRef.Form().ApplyRPCError(forms.ServerFieldError{
		Fields: map[string]string{
			"name": "name is reserved",
		},
	})
	dom.Flush()
	if got := dom.ByTestID("error-name").Text(); got != "name is reserved" {
		t.Errorf("direct ApplyRPCError name error got %q, want %q", got, "name is reserved")
	}
}

func TestA11yAnnouncements(t *testing.T) {
	ctx := a11y.WithContext(context.Background())
	form := forms.NewSignupForm(ctx)

	// Invalid submit -> Assertive announcement.
	if ok := form.Submit(ctx); ok {
		t.Fatalf("expected invalid Submit to return false")
	}
	anns := a11y.Announcements(ctx)
	if len(anns) != 1 {
		t.Fatalf("got %d announcements, want 1", len(anns))
	}
	if anns[0].Politeness != a11y.Assertive {
		t.Errorf("got politeness %v, want Assertive", anns[0].Politeness)
	}
	if !strings.Contains(anns[0].Message, "validation errors") {
		t.Errorf("unexpected announcement message %q", anns[0].Message)
	}

	// Reset -> Polite announcement.
	form.Reset(ctx)
	anns = a11y.Announcements(ctx)
	if len(anns) != 2 {
		t.Fatalf("got %d announcements, want 2", len(anns))
	}
	if anns[1].Politeness != a11y.Polite || anns[1].Message != "Form reset." {
		t.Errorf("got second announcement %+v, want Polite 'Form reset.'", anns[1])
	}
}

func BenchmarkFormValidate(b *testing.B) {
	ctx := context.Background()
	form := forms.NewSignupForm(ctx)
	form.Form().SetField("name", "Ada Lovelace")
	form.Form().SetField("email", "ada@example.com")
	form.Form().SetField("password", "analytical1843")
	form.Form().SetField("age", "28")
	form.Form().SetField("role", "developer")
	form.Form().SetField("terms", "true")

	b.ReportAllocs()
	for b.Loop() {
		if !form.Form().Validate() {
			b.Fatal("expected form to validate")
		}
	}
}
