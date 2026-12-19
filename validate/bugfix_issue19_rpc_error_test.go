package validate_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

type bugfixIssue19FieldErr struct {
	fields map[string]string
}

func (e bugfixIssue19FieldErr) Error() string                  { return "rpc failed" }
func (e bugfixIssue19FieldErr) FieldErrors() map[string]string { return e.fields }

type bugfixIssue19Signup struct {
	Email string
	Name  string
}

func bugfixIssue19SignupForm() *validate.Form[bugfixIssue19Signup] {
	schema := validate.NewSchema(
		validate.Field("email", func(s bugfixIssue19Signup) string { return s.Email }),
		validate.Field("name", func(s bugfixIssue19Signup) string { return s.Name }),
	)
	return validate.NewForm(context.Background(), bugfixIssue19Signup{Email: "a@example.com", Name: "Ada"}, schema)
}

func TestBugfixIssue19ApplyRPCErrorReplacesPreviousServerErrors(t *testing.T) {
	tests := []struct {
		name      string
		first     map[string]string
		second    map[string]string
		wantEmail string
		wantName  string
		wantValid bool
	}{
		{
			name:      "earlier field error cleared when next response omits it",
			first:     map[string]string{"email": "taken", "name": "reserved"},
			second:    map[string]string{"name": "reserved"},
			wantEmail: "",
			wantName:  "reserved",
			wantValid: false,
		},
		{
			name:      "empty response clears all server errors",
			first:     map[string]string{"email": "taken"},
			second:    map[string]string{},
			wantEmail: "",
			wantName:  "",
			wantValid: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			form := bugfixIssue19SignupForm()
			form.ApplyRPCError(bugfixIssue19FieldErr{fields: tc.first})
			form.ApplyRPCError(bugfixIssue19FieldErr{fields: tc.second})
			if got := form.FieldError(rx.Untracked(), "email"); got != tc.wantEmail {
				t.Fatalf("FieldError(email): got %q, want %q", got, tc.wantEmail)
			}
			if got := form.FieldError(rx.Untracked(), "name"); got != tc.wantName {
				t.Fatalf("FieldError(name): got %q, want %q", got, tc.wantName)
			}
			if got := form.IsValid(rx.Untracked()); got != tc.wantValid {
				t.Fatalf("Valid: got %v, want %v", got, tc.wantValid)
			}
		})
	}
}

func TestBugfixIssue19ApplyRPCErrorUnknownNamesAreNotFields(t *testing.T) {
	form := bugfixIssue19SignupForm()
	form.ApplyRPCError(bugfixIssue19FieldErr{fields: map[string]string{"address.street": "required"}})

	if got := form.FieldError(rx.Untracked(), "address.street"); got != "required" {
		t.Fatalf("FieldError(address.street): got %q, want %q", got, "required")
	}
	if form.IsValid(rx.Untracked()) {
		t.Fatal("Valid with unmapped server error: got true, want false")
	}

	// The unmapped error does not survive a Validate pass or a later response.
	if !form.Validate() {
		t.Fatal("Validate after unmapped server error: got false, want true")
	}
	if got := form.FieldError(rx.Untracked(), "address.street"); got != "" {
		t.Fatalf("FieldError(address.street) after Validate: got %q, want empty", got)
	}
}

func TestBugfixIssue19UnmappedErrorSurvivesFieldCreation(t *testing.T) {
	form := bugfixIssue19SignupForm()
	errSig := rx.At(form.FieldError, "nickname")
	form.ApplyRPCError(bugfixIssue19FieldErr{fields: map[string]string{"nickname": "too long"}})
	form.SetField("nickname", "x")

	if got := errSig(rx.Untracked()); got != "too long" {
		t.Fatalf("earlier FieldError reader after SetField: got %q, want %q", got, "too long")
	}
}
