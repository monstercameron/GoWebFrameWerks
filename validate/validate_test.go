package validate_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

type signupInput struct {
	Name  string
	Email string
	Age   int
	Score float64
}

func newSignupSchema() *validate.Schema[signupInput] {
	return validate.NewSchema(
		validate.Field("name", func(u signupInput) string { return u.Name },
			validate.Required("name required"),
			validate.MinLen(2, "name too short"),
			validate.MaxLen(20, "name too long"),
		),
		validate.Field("email", func(u signupInput) string { return u.Email },
			validate.Required("email required"),
			validate.Email("invalid email"),
		),
		validate.Field("age", func(u signupInput) int { return u.Age },
			validate.Range(18, 120, "age out of range"),
		),
		validate.Field("score", func(u signupInput) float64 { return u.Score },
			validate.Custom(func(v float64) string {
				if v < 0 {
					return "score must be non-negative"
				}
				return ""
			}),
		),
	)
}

func TestSchemaValidateAndErrors(t *testing.T) {
	schema := newSignupSchema()

	t.Run("valid input", func(t *testing.T) {
		errs := schema.Validate(signupInput{
			Name:  "Alice",
			Email: "alice@example.com",
			Age:   30,
			Score: 9.5,
		})
		if errs.HasErrors() {
			t.Fatalf("HasErrors() = true, want false: %v", errs)
		}
		if got := errs.Error(); got != "" {
			t.Fatalf("Error() = %q, want empty", got)
		}
	})

	t.Run("invalid fields and deterministic Error()", func(t *testing.T) {
		errs := schema.Validate(signupInput{
			Name:  " ",
			Email: "not-an-email",
			Age:   12,
			Score: -1,
		})
		if !errs.HasErrors() {
			t.Fatal("HasErrors() = false, want true")
		}
		if got, want := errs["name"], "name required"; got != want {
			t.Errorf("errs[name] = %q, want %q", got, want)
		}
		if got, want := errs["email"], "invalid email"; got != want {
			t.Errorf("errs[email] = %q, want %q", got, want)
		}
		if got, want := errs["age"], "age out of range"; got != want {
			t.Errorf("errs[age] = %q, want %q", got, want)
		}
		if got, want := errs["score"], "score must be non-negative"; got != want {
			t.Errorf("errs[score] = %q, want %q", got, want)
		}
		fe := errs.FieldErrors()
		if len(fe) != 4 {
			t.Errorf("len(FieldErrors()) = %d, want 4", len(fe))
		}
		msg := errs.Error()
		want := "age: age out of range; email: invalid email; name: name required; score: score must be non-negative"
		if msg != want {
			t.Errorf("Error() = %q, want %q", msg, want)
		}
	})

	t.Run("minlen and maxlen", func(t *testing.T) {
		errs := schema.Validate(signupInput{Name: "A", Email: "a@b.co", Age: 20})
		if got, want := errs["name"], "name too short"; got != want {
			t.Errorf("errs[name] = %q, want %q", got, want)
		}
		errs = schema.Validate(signupInput{Name: strings.Repeat("x", 21), Email: "a@b.co", Age: 20})
		if got, want := errs["name"], "name too long"; got != want {
			t.Errorf("errs[name] = %q, want %q", got, want)
		}
	})

	t.Run("nil schema", func(t *testing.T) {
		var nilSchema *validate.Schema[signupInput]
		if errs := nilSchema.Validate(signupInput{}); errs.HasErrors() {
			t.Fatalf("nil schema returned errors: %v", errs)
		}
	})
}

func TestEmailRuleEdgeCases(t *testing.T) {
	rule := validate.Email("bad")
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"alice@example.com", ""},
		{"user+tag@sub.domain.org", ""},
		{"no-at-sign.com", "bad"},
		{"@example.com", "bad"},
		{"alice@", "bad"},
		{"a@b@c.com", "bad"},
		{"alice@.example.com", "bad"},
		{"alice@example.com.", "bad"},
		{"alice@ex..ample.com", "bad"},
		{"alice@localhost", "bad"},
		{"alice @example.com", "bad"},
		{strings.Repeat("a", 250) + "@b.com", "bad"},
	}
	for _, tc := range cases {
		if got := rule(tc.in); got != tc.want {
			t.Errorf("Email(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

type rpcFieldErr struct {
	fields map[string]string
}

func (e rpcFieldErr) Error() string                  { return "validation failed" }
func (e rpcFieldErr) FieldErrors() map[string]string { return e.fields }

func TestFormLifecycleAndApplyRPCError(t *testing.T) {
	schema := newSignupSchema()
	initial := signupInput{Name: "Alice", Email: "alice@example.com", Age: 25, Score: 1}
	form := validate.NewForm(context.Background(), initial, schema)

	if got, want := form.FieldValue("name").Peek(), "Alice"; got != want {
		t.Fatalf("initial name = %q, want %q", got, want)
	}
	if got, want := form.FieldValue("age").Peek(), "25"; got != want {
		t.Fatalf("initial age = %q, want %q", got, want)
	}
	if !form.Valid(rx.Untracked()) {
		t.Fatal("initial Valid = false, want true")
	}

	form.TouchField("email")
	if !form.FieldTouched("email").Peek() {
		t.Fatal("email touched = false, want true")
	}

	form.SetField("email", "bad")
	form.SetField("age", "10")
	if form.Validate() {
		t.Fatal("Validate() = true, want false")
	}
	if form.Valid(rx.Untracked()) {
		t.Fatal("Valid() = true, want false")
	}
	if got, want := form.FieldError("email").Peek(), "invalid email"; got != want {
		t.Errorf("FieldError(email) = %q, want %q", got, want)
	}
	if got, want := form.FieldError("age").Peek(), "age out of range"; got != want {
		t.Errorf("FieldError(age) = %q, want %q", got, want)
	}

	// Invalid integer string for int field.
	form.SetField("age", "not-a-number")
	if form.Validate() {
		t.Fatal("Validate() with non-numeric age = true, want false")
	}
	if got := form.FieldError("age").Peek(); got == "" {
		t.Error("expected error for non-numeric age")
	}

	// Reset restores initial values and clears errors/touched.
	form.Reset()
	if got, want := form.FieldValue("email").Peek(), "alice@example.com"; got != want {
		t.Errorf("after Reset email = %q, want %q", got, want)
	}
	if form.FieldTouched("email").Peek() {
		t.Error("after Reset email touched = true, want false")
	}
	if got := form.FieldError("email").Peek(); got != "" {
		t.Errorf("after Reset email error = %q, want empty", got)
	}
	if !form.Valid(rx.Untracked()) {
		t.Error("after Reset Valid = false, want true")
	}

	// ApplyRPCError inspects wrapped structural FieldErrors() error.
	wrapped := fmt.Errorf("rpc call: %w", rpcFieldErr{fields: map[string]string{
		"email": "already registered",
		"extra": "server error",
	}})
	form.ApplyRPCError(nil)
	form.ApplyRPCError(errors.New("unrelated"))
	if !form.Valid(rx.Untracked()) {
		t.Error("unrelated error changed Valid to false")
	}
	form.ApplyRPCError(wrapped)
	if form.Valid(rx.Untracked()) {
		t.Error("ApplyRPCError did not mark form invalid")
	}
	if got, want := form.FieldError("email").Peek(), "already registered"; got != want {
		t.Errorf("FieldError(email) = %q, want %q", got, want)
	}
	if got, want := form.FieldError("extra").Peek(), "server error"; got != want {
		t.Errorf("FieldError(extra) = %q, want %q", got, want)
	}
}

func TestNumericFieldTypesInForm(t *testing.T) {
	type nums struct {
		I64 int64
		U   uint
		U64 uint64
		F32 float32
		B   bool
	}
	schema := validate.NewSchema(
		validate.Field("i64", func(n nums) int64 { return n.I64 }, validate.Range[int64](1, 10, "bad i64")),
		validate.Field("u", func(n nums) uint { return n.U }, validate.Range[uint](1, 10, "bad u")),
		validate.Field("u64", func(n nums) uint64 { return n.U64 }, validate.Range[uint64](1, 10, "bad u64")),
		validate.Field("f32", func(n nums) float32 { return n.F32 }, validate.Range[float32](0, 1, "bad f32")),
		validate.Field("b", func(n nums) bool { return n.B }, validate.Custom(func(v bool) string {
			if !v {
				return "must be true"
			}
			return ""
		})),
	)
	form := validate.NewForm(context.Background(), nums{I64: 5, U: 2, U64: 3, F32: 0.5, B: true}, schema)
	if !form.Validate() {
		t.Fatal("initial numeric form should be valid")
	}
	form.SetField("i64", "20")
	form.SetField("u", "0")
	form.SetField("u64", "99")
	form.SetField("f32", "2.5")
	form.SetField("b", "false")
	if form.Validate() {
		t.Fatal("updated numeric form should be invalid")
	}
	if got := form.FieldError("i64").Peek(); got != "bad i64" {
		t.Errorf("i64 err = %q", got)
	}
	if got := form.FieldError("u").Peek(); got != "bad u" {
		t.Errorf("u err = %q", got)
	}
	if got := form.FieldError("u64").Peek(); got != "bad u64" {
		t.Errorf("u64 err = %q", got)
	}
	if got := form.FieldError("f32").Peek(); got != "bad f32" {
		t.Errorf("f32 err = %q", got)
	}
	if got := form.FieldError("b").Peek(); got != "must be true" {
		t.Errorf("b err = %q", got)
	}
}
