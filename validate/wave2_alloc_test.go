package validate

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/racedetect"
)

type wave2User struct {
	Name    string
	Email   string
	Website string
	Role    string
	Age     int
	Confirm string
}

func wave2UserSchema() *Schema[wave2User] {
	return NewSchema(
		Field("name", func(u wave2User) string { return u.Name }, Required("required"), MinLen(2, "too short"), MaxLen(64, "too long")),
		Field("email", func(u wave2User) string { return u.Email }, Required("required"), Email("bad email")),
		Field("website", func(u wave2User) string { return u.Website }, URL("bad url")),
		Field("role", func(u wave2User) string { return u.Role }, OneOf([]string{"admin", "editor", "viewer"}, "invalid role")),
		Field("age", func(u wave2User) int { return u.Age }, Range(18, 120, "out of range")),
	)
}

func TestWave2AllocFieldRules(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	req := Required("required")
	minL := MinLen(3, "short")
	maxL := MaxLen(32, "long")
	email := Email("bad email")
	urlRule := URL("bad url")
	oneOf := OneOf([]string{"admin", "editor", "viewer"}, "bad role")
	rng := Range(18, 120, "bad age")
	pat, err := CompilePattern(`^[a-z0-9_-]{3,16}$`)
	if err != nil {
		t.Fatalf("CompilePattern failed: %v", err)
	}
	patRule := Pattern(pat, "bad slug")

	cases := []struct {
		name      string
		fn        func() string
		want      string
		maxAllocs float64
	}{
		{name: "Required/valid", fn: func() string { return req("alice") }, want: "", maxAllocs: 0},
		{name: "Required/invalid", fn: func() string { return req("   ") }, want: "required", maxAllocs: 0},
		{name: "MinLen/ascii_valid", fn: func() string { return minL("alice") }, want: "", maxAllocs: 0},
		{name: "MinLen/utf8_invalid", fn: func() string { return minL("é") }, want: "short", maxAllocs: 0},
		{name: "MaxLen/ascii_valid", fn: func() string { return maxL("alice") }, want: "", maxAllocs: 0},
		{name: "Email/valid", fn: func() string { return email("alice@example.com") }, want: "", maxAllocs: 0},
		{name: "Email/invalid", fn: func() string { return email("not-an-email") }, want: "bad email", maxAllocs: 0},
		{name: "URL/valid_https", fn: func() string { return urlRule("https://example.com:8443/docs") }, want: "", maxAllocs: 0},
		{name: "URL/valid_ipv6", fn: func() string { return urlRule("http://[::1]:8080/ok") }, want: "", maxAllocs: 0},
		{name: "URL/invalid_scheme", fn: func() string { return urlRule("javascript:alert(1)") }, want: "bad url", maxAllocs: 0},
		{name: "OneOf/hit", fn: func() string { return oneOf("editor") }, want: "", maxAllocs: 0},
		{name: "OneOf/miss", fn: func() string { return oneOf("guest") }, want: "bad role", maxAllocs: 0},
		{name: "Range/valid", fn: func() string { return rng(30) }, want: "", maxAllocs: 0},
		{name: "Range/invalid", fn: func() string { return rng(10) }, want: "bad age", maxAllocs: 0},
		// Pattern ceiling: 3 measured on Go 1.25.0 (native and wasm), 1 on Go 1.27.3.
		{name: "Pattern/valid", fn: func() string { return patRule("hello_world-1") }, want: "", maxAllocs: 3},
		{name: "Pattern/invalid", fn: func() string { return patRule("BAD!") }, want: "bad slug", maxAllocs: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			allocs := testing.AllocsPerRun(100, func() {
				got = tc.fn()
			})
			if got != tc.want {
				t.Fatalf("%s got %q, want %q", tc.name, got, tc.want)
			}
			t.Logf("%s: %.2f allocs/op (ceiling %.2f)", tc.name, allocs, tc.maxAllocs)
			if allocs > tc.maxAllocs {
				t.Errorf("%s allocs = %.2f, want <= %.2f", tc.name, allocs, tc.maxAllocs)
			}
		})
	}
}

func TestWave2AllocSchemaAndForm(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	schema := wave2UserSchema()
	validUser := wave2User{
		Name:    "Alice",
		Email:   "alice@example.com",
		Website: "https://example.com",
		Role:    "editor",
		Age:     30,
	}
	invalidUser := wave2User{
		Name:    "A",
		Email:   "bad",
		Website: "ftp://example.com",
		Role:    "guest",
		Age:     12,
	}

	t.Run("Schema.Validate/valid_no_cross", func(t *testing.T) {
		var errs Errors
		allocs := testing.AllocsPerRun(100, func() {
			errs = schema.Validate(validUser)
		})
		if errs.HasErrors() {
			t.Fatalf("unexpected errors: %v", errs)
		}
		t.Logf("Schema.Validate(valid, 5 fields): %.2f allocs/op", allocs)
		if allocs > 1 {
			t.Errorf("Schema.Validate(valid) allocs = %.2f, want <= 1", allocs)
		}
	})

	t.Run("Schema.Validate/invalid_5_errors", func(t *testing.T) {
		var errs Errors
		allocs := testing.AllocsPerRun(100, func() {
			errs = schema.Validate(invalidUser)
		})
		if len(errs) != 5 {
			t.Fatalf("got %d errors, want 5: %v", len(errs), errs)
		}
		t.Logf("Schema.Validate(invalid, 5 errors): %.2f allocs/op", allocs)
		if allocs > 3 {
			t.Errorf("Schema.Validate(invalid) allocs = %.2f, want <= 3", allocs)
		}
	})

	crossSchema := NewSchema(
		Field("name", func(u wave2User) string { return u.Name }, Required("required")),
		Field("confirm", func(u wave2User) string { return u.Confirm }, Required("required")),
		EqualsField[wave2User]("confirm", "name", "mismatch"),
	)
	t.Run("Schema.Validate/with_cross_valid", func(t *testing.T) {
		u := wave2User{Name: "Alice", Confirm: "Alice"}
		var errs Errors
		allocs := testing.AllocsPerRun(100, func() {
			errs = crossSchema.Validate(u)
		})
		if errs.HasErrors() {
			t.Fatalf("unexpected errors: %v", errs)
		}
		t.Logf("Schema.Validate(with cross, valid): %.2f allocs/op", allocs)
		if allocs > 4 {
			t.Errorf("Schema.Validate(with cross) allocs = %.2f, want <= 4", allocs)
		}
	})

	t.Run("Form.Validate/clean", func(t *testing.T) {
		form := NewForm(context.Background(), validUser, schema)
		var ok bool
		allocs := testing.AllocsPerRun(100, func() {
			ok = form.Validate()
		})
		if !ok {
			t.Fatal("expected valid form")
		}
		t.Logf("Form.Validate(clean, 5 fields): %.2f allocs/op", allocs)
		if allocs > 4 {
			t.Errorf("Form.Validate(clean) allocs = %.2f, want <= 4", allocs)
		}
	})

	t.Run("Form.Validate/dirty", func(t *testing.T) {
		form := NewForm(context.Background(), validUser, schema)
		form.SetField("age", "31")
		form.SetField("email", "bob@example.com")
		var ok bool
		allocs := testing.AllocsPerRun(100, func() {
			ok = form.Validate()
		})
		if !ok {
			t.Fatal("expected valid form")
		}
		t.Logf("Form.Validate(dirty, 5 fields): %.2f allocs/op", allocs)
		if allocs > 4 {
			t.Errorf("Form.Validate(dirty) allocs = %.2f, want <= 4", allocs)
		}
	})

	t.Run("Errors.Error/empty", func(t *testing.T) {
		var errs Errors
		var s string
		allocs := testing.AllocsPerRun(100, func() {
			s = errs.Error()
		})
		if s != "" {
			t.Fatalf("got %q, want \"\"", s)
		}
		if allocs > 0 {
			t.Errorf("Errors.Error(empty) allocs = %.2f, want 0", allocs)
		}
	})

	t.Run("Errors.Error/3_fields", func(t *testing.T) {
		errs := Errors{"email": "bad", "name": "required", "age": "range"}
		var s string
		allocs := testing.AllocsPerRun(100, func() {
			s = errs.Error()
		})
		want := "age: range; email: bad; name: required"
		if s != want {
			t.Fatalf("got %q, want %q", s, want)
		}
		t.Logf("Errors.Error(3 fields): %.2f allocs/op", allocs)
		if allocs > 6 {
			t.Errorf("Errors.Error(3 fields) allocs = %.2f, want <= 6", allocs)
		}
	})
}

func TestWave2AllocPatternScaling(t *testing.T) {
	if racedetect.Enabled {
		t.Skip("allocation counts are not meaningful under the race detector")
	}
	pat, err := CompilePattern(`^(a+)+b$`)
	if err != nil {
		t.Fatalf("CompilePattern failed: %v", err)
	}
	sizes := []int{10, 100, 1000}
	allocsBySize := make(map[int]float64, len(sizes))

	for _, n := range sizes {
		input := strings.Repeat("a", n) + "c" // guaranteed mismatch (ReDoS trap for backtracking engines)
		var matched bool
		allocs := testing.AllocsPerRun(20, func() {
			matched = pat.MatchString(input)
		})
		if matched {
			t.Fatalf("expected mismatch for n=%d", n)
		}
		allocsBySize[n] = allocs
		t.Logf("Pattern.MatchString(n=%d): %.2f allocs/op", n, allocs)
	}

	// Thompson NFA allocates per MatchString call independent of input length (aside from rune slice).
	if allocsBySize[1000] > allocsBySize[10]+4 {
		t.Errorf("Pattern.MatchString allocs grew with input size: n=10 %.2f, n=1000 %.2f", allocsBySize[10], allocsBySize[1000])
	}
}

func BenchmarkWave2ValidateRules(b *testing.B) {
	req := Required("required")
	minL := MinLen(3, "short")
	email := Email("bad email")
	urlRule := URL("bad url")
	oneOf := OneOf([]string{"admin", "editor", "viewer"}, "bad role")
	rng := Range(18, 120, "bad age")
	pat, err := CompilePattern(`^[a-z0-9_-]{3,16}$`)
	if err != nil {
		b.Fatal(err)
	}

	b.Run("Required/valid", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = req("alice")
		}
	})
	b.Run("MinLen/valid", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = minL("alice")
		}
	})
	b.Run("Email/valid", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = email("alice@example.com")
		}
	})
	b.Run("URL/valid_https", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = urlRule("https://example.com:8443/docs")
		}
	})
	b.Run("OneOf/hit", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = oneOf("editor")
		}
	})
	b.Run("Range/valid", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = rng(30)
		}
	})
	b.Run("Pattern/valid", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = pat.MatchString("hello_world-1")
		}
	})
	b.Run("Pattern/redos_100", func(b *testing.B) {
		redos, err := CompilePattern(`^(a+)+b$`)
		if err != nil {
			b.Fatal(err)
		}
		in := strings.Repeat("a", 100) + "c"
		b.ReportAllocs()
		for b.Loop() {
			_ = redos.MatchString(in)
		}
	})
}

func BenchmarkWave2ValidateSchema(b *testing.B) {
	schema := wave2UserSchema()
	validUser := wave2User{
		Name:    "Alice",
		Email:   "alice@example.com",
		Website: "https://example.com",
		Role:    "editor",
		Age:     30,
	}
	invalidUser := wave2User{
		Name:    "A",
		Email:   "bad",
		Website: "ftp://example.com",
		Role:    "guest",
		Age:     12,
	}

	b.Run("Schema/valid", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = schema.Validate(validUser)
		}
	})
	b.Run("Schema/invalid", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = schema.Validate(invalidUser)
		}
	})
	b.Run("Form/clean", func(b *testing.B) {
		form := NewForm(context.Background(), validUser, schema)
		b.ReportAllocs()
		for b.Loop() {
			_ = form.Validate()
		}
	})
}
