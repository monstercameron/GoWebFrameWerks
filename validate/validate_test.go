package validate_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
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
		{"alice@localhost", ""},
		{"a@!!.com", "bad"},
		{"a@-x.com", "bad"},
		{"<b>@x.com", "bad"},
		{"a@x.-", "bad"},
		{"a@xn--mnchen-3ya.de", ""},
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

	if got, want := form.FieldValue(rx.Untracked(), "name"), "Alice"; got != want {
		t.Fatalf("initial name = %q, want %q", got, want)
	}
	if got, want := form.FieldValue(rx.Untracked(), "age"), "25"; got != want {
		t.Fatalf("initial age = %q, want %q", got, want)
	}
	if !form.IsValid(rx.Untracked()) {
		t.Fatal("initial Valid = false, want true")
	}

	form.TouchField("email")
	if !form.IsFieldTouched(rx.Untracked(), "email") {
		t.Fatal("email touched = false, want true")
	}

	form.SetField("email", "bad")
	form.SetField("age", "10")
	if form.Validate() {
		t.Fatal("Validate() = true, want false")
	}
	if form.IsValid(rx.Untracked()) {
		t.Fatal("Valid() = true, want false")
	}
	if got, want := form.FieldError(rx.Untracked(), "email"), "invalid email"; got != want {
		t.Errorf("FieldError(email) = %q, want %q", got, want)
	}
	if got, want := form.FieldError(rx.Untracked(), "age"), "age out of range"; got != want {
		t.Errorf("FieldError(age) = %q, want %q", got, want)
	}

	// Invalid integer string for int field.
	form.SetField("age", "not-a-number")
	if form.Validate() {
		t.Fatal("Validate() with non-numeric age = true, want false")
	}
	if got := form.FieldError(rx.Untracked(), "age"); got == "" {
		t.Error("expected error for non-numeric age")
	}

	// Reset restores initial values and clears errors/touched.
	form.Reset()
	if got, want := form.FieldValue(rx.Untracked(), "email"), "alice@example.com"; got != want {
		t.Errorf("after Reset email = %q, want %q", got, want)
	}
	if form.IsFieldTouched(rx.Untracked(), "email") {
		t.Error("after Reset email touched = true, want false")
	}
	if got := form.FieldError(rx.Untracked(), "email"); got != "" {
		t.Errorf("after Reset email error = %q, want empty", got)
	}
	if !form.IsValid(rx.Untracked()) {
		t.Error("after Reset Valid = false, want true")
	}

	// ApplyRPCError inspects wrapped structural FieldErrors() error.
	wrapped := fmt.Errorf("rpc call: %w", rpcFieldErr{fields: map[string]string{
		"email": "already registered",
		"extra": "server error",
	}})
	form.ApplyRPCError(nil)
	form.ApplyRPCError(errors.New("unrelated"))
	if !form.IsValid(rx.Untracked()) {
		t.Error("unrelated error changed Valid to false")
	}
	form.ApplyRPCError(wrapped)
	if form.IsValid(rx.Untracked()) {
		t.Error("ApplyRPCError did not mark form invalid")
	}
	if got, want := form.FieldError(rx.Untracked(), "email"), "already registered"; got != want {
		t.Errorf("FieldError(email) = %q, want %q", got, want)
	}
	if got, want := form.FieldError(rx.Untracked(), "extra"), "server error"; got != want {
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
	if got := form.FieldError(rx.Untracked(), "i64"); got != "bad i64" {
		t.Errorf("i64 err = %q", got)
	}
	if got := form.FieldError(rx.Untracked(), "u"); got != "bad u" {
		t.Errorf("u err = %q", got)
	}
	if got := form.FieldError(rx.Untracked(), "u64"); got != "bad u64" {
		t.Errorf("u64 err = %q", got)
	}
	if got := form.FieldError(rx.Untracked(), "f32"); got != "bad f32" {
		t.Errorf("f32 err = %q", got)
	}
	if got := form.FieldError(rx.Untracked(), "b"); got != "must be true" {
		t.Errorf("b err = %q", got)
	}
}

func TestRangeRejectsNaN(t *testing.T) {
	f64Rule := validate.Range[float64](0, 100, "out of range")
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.01, 100.01} {
		if got := f64Rule(v); got != "out of range" {
			t.Errorf("Range(0,100)(%v) = %q, want %q", v, got, "out of range")
		}
	}
	for _, v := range []float64{0, 50.5, 100} {
		if got := f64Rule(v); got != "" {
			t.Errorf("Range(0,100)(%v) = %q, want empty", v, got)
		}
	}

	f32Rule := validate.Range[float32](0, 1, "bad f32")
	if got := f32Rule(float32(math.NaN())); got != "bad f32" {
		t.Errorf("Range[float32](NaN) = %q, want %q", got, "bad f32")
	}

	// String-parsed "NaN" through Form.SetField + Form.Validate must also fail.
	type metric struct{ Score float64 }
	schema := validate.NewSchema(
		validate.Field("score", func(m metric) float64 { return m.Score },
			validate.Range[float64](0, 10, "score out of range"),
		),
	)
	form := validate.NewForm(context.Background(), metric{Score: 5}, schema)
	form.SetField("score", "NaN")
	if form.Validate() {
		t.Fatal("Validate() accepted NaN string, want false")
	}
	if got := form.FieldError(rx.Untracked(), "score"); got != "score out of range" {
		t.Errorf("FieldError(score) = %q, want %q", got, "score out of range")
	}
}

func TestApplyRPCErrorSkipsEmptyMessages(t *testing.T) {
	schema := newSignupSchema()
	initial := signupInput{Name: "Alice", Email: "alice@example.com", Age: 25, Score: 1}
	form := validate.NewForm(context.Background(), initial, schema)

	// Only empty messages: must not flip Valid to false.
	form.ApplyRPCError(rpcFieldErr{fields: map[string]string{
		"email": "",
		"ghost": "",
	}})
	if !form.IsValid(rx.Untracked()) {
		t.Fatal("ApplyRPCError with only empty messages marked form invalid")
	}
	if got := form.FieldError(rx.Untracked(), "email"); got != "" {
		t.Fatalf("FieldError(email) = %q, want empty", got)
	}

	// Mixed empty and non-empty messages: applies non-empty and marks invalid.
	form.ApplyRPCError(rpcFieldErr{fields: map[string]string{
		"email": "",
		"name":  "already taken",
	}})
	if form.IsValid(rx.Untracked()) {
		t.Fatal("ApplyRPCError with non-empty message did not mark form invalid")
	}
	if got := form.FieldError(rx.Untracked(), "email"); got != "" {
		t.Fatalf("FieldError(email) = %q, want empty", got)
	}
	if got := form.FieldError(rx.Untracked(), "name"); got != "already taken" {
		t.Fatalf("FieldError(name) = %q, want %q", got, "already taken")
	}
}

func TestFormConcurrentRaceAndReactiveReaders(t *testing.T) {
	ctx, root := rx.NewRootContext(context.Background())
	defer root.Dispose()

	schema := newSignupSchema()
	initial := signupInput{Name: "Alice", Email: "alice@example.com", Age: 25, Score: 1}
	form := validate.NewForm(ctx, initial, schema)

	// Reactive reader reading Form accessors during concurrent writes must not deadlock.
	rx.WatchSync(ctx, func(tr *rx.Track) {
		_ = form.IsValid(tr)
		_ = form.FieldValue(tr, "email")
		_ = form.FieldError(tr, "email")
		_ = form.IsFieldTouched(tr, "email")
	})

	const workers = 6
	const iters = 80
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := range workers {
		go func(id int) {
			defer wg.Done()
			for i := range iters {
				switch (id + i) % 5 {
				case 0:
					if i%2 == 0 {
						form.SetField("email", "bad-email")
					} else {
						form.SetField("email", "ok@example.com")
					}
				case 1:
					_ = form.Validate()
				case 2:
					form.Reset()
				case 3:
					form.TouchField("email")
					form.ApplyRPCError(rpcFieldErr{fields: map[string]string{"email": "rpc err"}})
				case 4:
					_ = form.FieldValue(rx.Untracked(), "email")
					_ = form.FieldError(rx.Untracked(), "email")
					_ = form.IsValid(rx.Untracked())
				}
			}
		}(w)
	}
	wg.Wait()

	// Final deterministic checks after concurrent operations finish.
	form.Reset()
	if !form.IsValid(rx.Untracked()) || form.FieldError(rx.Untracked(), "email") != "" || form.FieldValue(rx.Untracked(), "email") != "alice@example.com" {
		t.Fatalf("inconsistent state after Reset: valid=%v err=%q val=%q",
			form.IsValid(rx.Untracked()), form.FieldError(rx.Untracked(), "email"), form.FieldValue(rx.Untracked(), "email"))
	}
	form.SetField("email", "invalid")
	if form.Validate() || form.IsValid(rx.Untracked()) || form.FieldError(rx.Untracked(), "email") != "invalid email" {
		t.Fatalf("inconsistent state after Validate: valid=%v err=%q",
			form.IsValid(rx.Untracked()), form.FieldError(rx.Untracked(), "email"))
	}
}
