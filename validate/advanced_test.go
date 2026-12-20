package validate_test

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

func TestPatternAndPatternString(t *testing.T) {
	t.Run("Pattern accepts stdlib *regexp.Regexp", func(t *testing.T) {
		re := regexp.MustCompile(`^[A-Z]{2}-\d{4}$`)
		rule := validate.Pattern(re, "invalid code")

		if got := rule(""); got != "" {
			t.Errorf("empty string = %q, want empty", got)
		}
		if got := rule("AB-1234"); got != "" {
			t.Errorf("valid code = %q, want empty", got)
		}
		if got := rule("ab-1234"); got != "invalid code" {
			t.Errorf("invalid code = %q, want %q", got, "invalid code")
		}
		if got := validate.Pattern(nil, "ignored")("anything"); got != "" {
			t.Errorf("nil matcher = %q, want empty", got)
		}
	})

	t.Run("PatternString zero-dep regex engine", func(t *testing.T) {
		cases := []struct {
			name  string
			expr  string
			match []string
			fail  []string
		}{
			{
				name:  "anchored slug",
				expr:  `^[a-z0-9]+(?:-[a-z0-9]+)*$`,
				match: []string{"a", "hello-world-123", "go2"},
				fail:  []string{"-leading", "trailing-", "double--dash", "Upper", "a b"},
			},
			{
				name:  "shorthands and quantifiers",
				expr:  `^\d{3}-\w{2,4}\s*!?$`,
				match: []string{"123-ab", "999-a_Z9 !", "000-123   "},
				fail:  []string{"12-ab", "123-a", "123-abcde", "abc-de"},
			},
			{
				name:  "alternation and negated class",
				expr:  `^(cat|dog|[^0-9]{2})$`,
				match: []string{"cat", "dog", "xy", "a!"},
				fail:  []string{"bird", "1a", "99", "cats"},
			},
			{
				name:  "unanchored substring and escaped dot",
				expr:  `\.go$`,
				match: []string{"main.go", "dir/test.go"},
				fail:  []string{"maingo", "main.go.bak"},
			},
			{
				name:  "open-ended repeat and lazy quantifier",
				expr:  `^a{2,}b+?c?$`,
				match: []string{"aab", "aaaabbb", "aabbc"},
				fail:  []string{"ab", "aa", "aabcc"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rule := validate.PatternString(tc.expr, "mismatch")
				if got := rule(""); got != "" {
					t.Fatalf("empty value = %q, want empty", got)
				}
				for _, s := range tc.match {
					if got := rule(s); got != "" {
						t.Errorf("PatternString(%q)(%q) = %q, want empty", tc.expr, s, got)
					}
				}
				for _, s := range tc.fail {
					if got := rule(s); got != "mismatch" {
						t.Errorf("PatternString(%q)(%q) = %q, want mismatch", tc.expr, s, got)
					}
				}
			})
		}
	})

	t.Run("invalid pattern syntax and linear-time ReDoS safety", func(t *testing.T) {
		for _, bad := range []string{"(unclosed", "[abc", `*bad`, `a\`, `a{5,2}`} {
			if _, err := validate.CompilePattern(bad); err == nil {
				t.Errorf("CompilePattern(%q) succeeded, want error", bad)
			}
			rule := validate.PatternString(bad, "bad pattern")
			if got := rule("x"); got != "bad pattern" {
				t.Errorf("invalid PatternString(%q)(x) = %q, want %q", bad, got, "bad pattern")
			}
			if got := rule(""); got != "" {
				t.Errorf("invalid PatternString(%q)('') = %q, want empty", bad, got)
			}
		}

		// Classic catastrophic backtracking pattern must complete in linear time.
		m, err := validate.CompilePattern(`^(a+)+$`)
		if err != nil {
			t.Fatalf("CompilePattern failed: %v", err)
		}
		if m.MatchString(strings.Repeat("a", 40) + "b") {
			t.Fatal("expected false for non-matching ReDoS input")
		}
		if !m.MatchString(strings.Repeat("a", 40)) {
			t.Fatal("expected true for matching input")
		}
	})
}

func TestURLRule(t *testing.T) {
	rule := validate.URL("invalid url")
	valid := []string{
		"",
		"http://example.com",
		"https://example.com/path?a=1&b=2#frag",
		"HTTPS://Sub.Example.COM:8443/v1",
		"http://localhost:8080/health",
		"http://[::1]:3000/test",
		"https://[2001:db8::1]/",
		"https://user:pass@example.com/private",
	}
	for _, u := range valid {
		if got := rule(u); got != "" {
			t.Errorf("URL(%q) = %q, want empty", u, got)
		}
	}

	invalid := []string{
		"example.com",
		"ftp://example.com",
		"javascript:alert(1)",
		"data:text/html,<h1>x</h1>",
		"http://",
		"https://",
		"https:///only-path",
		"http://:8080",
		"http://example.com:0",
		"http://example.com:65536",
		"http://example.com:abc",
		"http://bad host.com",
		"http://.example.com",
		"http://example.com.",
		"http://ex..ample.com",
		"http://-bad.example.com",
		"http://@example.com",
		"http://[::1]extra",
		"http://[]",
		"http://example.com\n",
	}
	for _, u := range invalid {
		if got := rule(u); got != "invalid url" {
			t.Errorf("URL(%q) = %q, want %q", u, got, "invalid url")
		}
	}
}

func TestOneOfRule(t *testing.T) {
	allowed := []string{"admin", "editor", "viewer"}
	rule := validate.OneOf(allowed, "invalid role")
	// Mutating caller slice must not affect the rule.
	allowed[0] = "mutated"

	for _, okVal := range []string{"admin", "editor", "viewer"} {
		if got := rule(okVal); got != "" {
			t.Errorf("OneOf(%q) = %q, want empty", okVal, got)
		}
	}
	for _, badVal := range []string{"", "mutated", "Admin", "guest"} {
		if got := rule(badVal); got != "invalid role" {
			t.Errorf("OneOf(%q) = %q, want %q", badVal, got, "invalid role")
		}
	}
}

func TestEqualsFieldSchemaAndForm(t *testing.T) {
	type passwordForm struct {
		Password string
		Confirm  string
	}

	schema := validate.NewSchema(
		validate.Field("password", func(p passwordForm) string { return p.Password },
			validate.Required("password required"),
			validate.MinLen(6, "too short"),
		),
		validate.Field("confirm", func(p passwordForm) string { return p.Confirm },
			validate.Required("confirm required"),
		),
		validate.EqualsField[passwordForm]("confirm", "password", "passwords must match"),
	)

	// Schema.Validate: mismatch detected.
	errs := schema.Validate(passwordForm{Password: "secret123", Confirm: "secret999"})
	if got := errs["confirm"]; got != "passwords must match" {
		t.Fatalf("Schema.Validate confirm err = %q, want %q", got, "passwords must match")
	}

	// Schema.Validate: Required fails first and is not clobbered by EqualsField.
	errs = schema.Validate(passwordForm{Password: "secret123", Confirm: ""})
	if got := errs["confirm"]; got != "confirm required" {
		t.Fatalf("Schema.Validate empty confirm err = %q, want %q", got, "confirm required")
	}

	// Schema.Validate: matching passwords pass.
	if errs := schema.Validate(passwordForm{Password: "secret123", Confirm: "secret123"}); errs.HasErrors() {
		t.Fatalf("Schema.Validate matching returned errors: %v", errs)
	}

	// Form.Validate with schema EqualsField.
	form := validate.NewForm(context.Background(), passwordForm{Password: "secret123", Confirm: "secret123"}, schema)
	if !form.Validate() {
		t.Fatal("initial matching form should be valid")
	}
	form.SetField("confirm", "different")
	if form.Validate() {
		t.Fatal("mismatched form should be invalid")
	}
	if got := form.FieldError(rx.Untracked(), "confirm"); got != "passwords must match" {
		t.Fatalf("Form confirm error = %q, want %q", got, "passwords must match")
	}
	form.SetField("password", "different")
	if !form.Validate() {
		t.Fatalf("re-matched form should be valid, got confirm err %q", form.FieldError(rx.Untracked(), "confirm"))
	}

	// Dynamic Form.EqualsField method without schema cross-rule.
	plainSchema := validate.NewSchema(
		validate.Field("email", func(p passwordForm) string { return p.Password }),
		validate.Field("emailConfirm", func(p passwordForm) string { return p.Confirm }),
	)
	f2 := validate.NewForm(context.Background(), passwordForm{}, plainSchema)
	f2.EqualsField("emailConfirm", "email", "emails must match")
	f2.SetField("email", "a@b.com")
	f2.SetField("emailConfirm", "x@y.com")
	if f2.Validate() {
		t.Fatal("Form.EqualsField should fail when values differ")
	}
	if got := f2.FieldError(rx.Untracked(), "emailConfirm"); got != "emails must match" {
		t.Fatalf("emailConfirm err = %q, want %q", got, "emails must match")
	}
	f2.SetField("emailConfirm", "a@b.com")
	if !f2.Validate() {
		t.Fatal("Form.EqualsField should pass when values match")
	}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	// The condition is driven by real debounce timers inside the validator, so
	// poll on a ticker with a deadline.
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(timeout)
	for !cond() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func TestAsyncValidatorDebounceAndStaleCancellation(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	av := validate.NewAsyncValidator(ctx, 35*time.Millisecond)
	var calls atomic.Int32
	var lastSeen sync.Mutex
	var seenVals []string

	av.Register("username", func(_ context.Context, val string) string {
		calls.Add(1)
		lastSeen.Lock()
		seenVals = append(seenVals, val)
		lastSeen.Unlock()
		if val == "taken" {
			return "username already taken"
		}
		return ""
	})

	if av.IsValidating(rx.Untracked(), "username") {
		t.Fatal("initial Validating = true, want false")
	}

	// Rapid typing should debounce down to a single check ("taken").
	av.Check("username", "t")
	av.Check("username", "ta")
	av.Check("username", "tak")
	av.Check("username", "taken")

	if !av.IsValidating(rx.Untracked(), "username") || !av.IsAnyValidating(rx.Untracked()) {
		t.Fatal("Validating should be true while debounced check is pending")
	}

	waitUntil(t, 2*time.Second, func() bool {
		return !av.IsValidating(rx.Untracked(), "username")
	}, "debounced async validation to finish")

	if got := av.FieldError(rx.Untracked(), "username"); got != "username already taken" {
		t.Fatalf("FieldError = %q, want %q", got, "username already taken")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("debounced rule invoked %d times, want 1", got)
	}
	lastSeen.Lock()
	if !slices.Equal(seenVals, []string{"taken"}) {
		t.Fatalf("seenVals = %v, want [taken]", seenVals)
	}
	lastSeen.Unlock()

	// Stale in-flight cancellation: slow check #1 must be cancelled when check #2 starts.
	av2 := validate.NewAsyncValidator(ctx, 0)
	firstStarted := make(chan struct{})
	firstCancelled := make(chan struct{})
	allowSecond := make(chan struct{})

	av2.Register("slug", func(checkCtx context.Context, val string) string {
		if val == "slow-bad" {
			close(firstStarted)
			<-checkCtx.Done()
			close(firstCancelled)
			return "stale error must be ignored"
		}
		<-allowSecond
		return ""
	})

	av2.Check("slug", "slow-bad")
	<-firstStarted
	av2.Check("slug", "fast-good")

	select {
	case <-firstCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("stale in-flight check context was not cancelled")
	}

	close(allowSecond)
	waitUntil(t, 2*time.Second, func() bool {
		return !av2.IsValidating(rx.Untracked(), "slug")
	}, "second check to complete")

	if got := av2.FieldError(rx.Untracked(), "slug"); got != "" {
		t.Fatalf("stale result leaked into FieldError: %q", got)
	}
}

func TestFormAsyncRuleIntegration(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type account struct{ Username string }
	schema := validate.NewSchema(
		validate.Field("username", func(a account) string { return a.Username }, validate.Required("required")),
	)
	form := validate.NewForm(ctx, account{Username: "alice"}, schema)

	var validatingTransitions []bool
	var mu sync.Mutex
	rx.WatchSync(ctx, func(tr *rx.Track) {
		v := form.IsValidating(tr, "username")
		mu.Lock()
		validatingTransitions = append(validatingTransitions, v)
		mu.Unlock()
	})

	form.AddAsyncRule("username", 20*time.Millisecond, func(_ context.Context, val string) string {
		if val == "admin" {
			return "reserved username"
		}
		return ""
	})

	form.SetField("username", "admin")
	waitUntil(t, 2*time.Second, func() bool {
		return !form.IsValidating(rx.Untracked(), "username") && form.FieldError(rx.Untracked(), "username") == "reserved username"
	}, "async form error to appear")

	if form.IsValid(rx.Untracked()) {
		t.Fatal("form.Valid = true after async error, want false")
	}

	form.SetField("username", "bob")
	waitUntil(t, 2*time.Second, func() bool {
		return !form.IsValidating(rx.Untracked(), "username") && form.FieldError(rx.Untracked(), "username") == ""
	}, "async form error to clear")

	if !form.IsValid(rx.Untracked()) {
		t.Fatal("form.Valid = false after async pass, want true")
	}

	mu.Lock()
	hasTrue := slices.Contains(validatingTransitions, true)
	mu.Unlock()
	if !hasTrue {
		t.Fatalf("expected reactive Validating watcher to observe true, got %v", validatingTransitions)
	}

	// Reset cancels pending check and keeps error clear.
	form.SetField("username", "admin")
	form.Reset()
	if form.IsValidating(rx.Untracked(), "username") {
		t.Fatal("Reset did not clear Validating status")
	}
	if got := form.FieldError(rx.Untracked(), "username"); got != "" {
		t.Fatalf("Reset did not clear error: %q", got)
	}
}

func TestFieldArray(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	type tag struct {
		Name string
	}
	tagSchema := validate.NewSchema(
		validate.Field("name", func(x tag) string { return x.Name }, validate.Required("tag required")),
	)

	seed := []tag{{Name: "go"}, {Name: ""}}
	fa := validate.NewFieldArray(seed, tagSchema)
	seed[0].Name = "mutated"

	if got := fa.Items(rx.Untracked()); len(got) != 2 || got[0].Name != "go" {
		t.Fatalf("initial Items = %+v, want [{go} {}]", got)
	}

	// Reactive Len watcher.
	observedLen := 0
	rx.WatchSync(ctx, func(tr *rx.Track) {
		observedLen = fa.Len(tr)
	})
	if observedLen != 2 {
		t.Fatalf("initial observedLen = %d, want 2", observedLen)
	}

	fa.Append(tag{Name: "wasm"})
	if observedLen != 3 {
		t.Fatalf("after Append observedLen = %d, want 3", observedLen)
	}

	if fa.ValidateAll() {
		t.Fatal("ValidateAll() = true with empty tag, want false")
	}
	if fa.IsValid(rx.Untracked()) {
		t.Fatal("Valid() = true, want false")
	}
	if got := fa.ItemError(rx.Untracked(), 1)["name"]; got != "tag required" {
		t.Fatalf("ItemError(1) = %q, want %q", got, "tag required")
	}

	// Move invalid item from index 1 to index 2 and verify error moves with it.
	fa.Move(1, 2)
	items := fa.Items(rx.Untracked())
	if items[0].Name != "go" || items[1].Name != "wasm" || items[2].Name != "" {
		t.Fatalf("after Move(1,2) items = %+v", items)
	}
	if got := fa.ItemError(rx.Untracked(), 2)["name"]; got != "tag required" {
		t.Fatalf("after Move(1,2) ItemError(2) = %q, want %q", got, "tag required")
	}

	// Move backward from 2 to 0.
	fa.Move(2, 0)
	items = fa.Items(rx.Untracked())
	if items[0].Name != "" || items[1].Name != "go" || items[2].Name != "wasm" {
		t.Fatalf("after Move(2,0) items = %+v", items)
	}

	// Out-of-bounds operations are safe no-ops.
	fa.Move(-1, 0)
	fa.Move(0, 99)
	fa.Move(1, 1)
	fa.Remove(-1)
	fa.Remove(99)

	// Remove invalid item at index 0 -> remaining items valid.
	fa.Remove(0)
	if !fa.IsValid(rx.Untracked()) {
		t.Fatal("Valid() should become true after removing invalid item")
	}
	if !fa.ValidateAll() {
		t.Fatal("ValidateAll() should return true for remaining valid items")
	}

	// Update and Set work cleanly.
	fa.Set(0, tag{Name: "golang"})
	fa.Update(1, func(x *tag) { x.Name = "webassembly" })
	items = fa.Items(rx.Untracked())
	if items[0].Name != "golang" || items[1].Name != "webassembly" {
		t.Fatalf("after Set/Update items = %+v", items)
	}
	if errs := fa.Errors(rx.Untracked()); len(errs) != 2 {
		t.Fatalf("len(Errors) = %d, want 2", len(errs))
	}

	// Nil FieldArray safety.
	var nilFA *validate.FieldArray[tag]
	nilFA.Append(tag{Name: "x"})
	nilFA.Remove(0)
	nilFA.Move(0, 1)
	if !nilFA.ValidateAll() || !nilFA.IsValid(rx.Untracked()) || nilFA.Len(rx.Untracked()) != 0 {
		t.Fatal("nil FieldArray returned unexpected state")
	}
}
