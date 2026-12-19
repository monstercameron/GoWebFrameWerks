//go:build js && wasm

package validate

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func TestWasmCompilePatternParityAndEdges(t *testing.T) {
	t.Run("nil compiledPattern safety", func(t *testing.T) {
		var cp *compiledPattern
		if cp.MatchString("anything") {
			t.Fatalf("nil compiledPattern.MatchString = %v, want %v", true, false)
		}
	})

	t.Run("syntax parity cases", func(t *testing.T) {
		cases := []struct {
			name    string
			expr    string
			matches []string
			fails   []string
		}{
			{
				name:    "dot does not match newline",
				expr:    `^a.b$`,
				matches: []string{"axb", "a b", "a\u2028b"},
				fails:   []string{"a\nb", "ab"},
			},
			{
				name:    "literal closing bracket first in class",
				expr:    `^[]a]$`,
				matches: []string{"]", "a"},
				fails:   []string{"b", "[]"},
			},
			{
				name:    "negated and shorthand classes",
				expr:    `^\D\W\S$`,
				matches: []string{"a!x", "z-9"},
				fails:   []string{"1!x", "aa!", "a! "},
			},
			{
				name:    "escapes t n r",
				expr:    `^\t\n\r$`,
				matches: []string{"\t\n\r"},
				fails:   []string{"tnr"},
			},
			{
				name:    "unicode whitespace matches \\s",
				expr:    `^\s+$`,
				matches: []string{" \t\u00a0\u2028"},
				fails:   []string{"a"},
			},
			{
				name:    "malformed braces treated as literal",
				expr:    `^a{abc}$`,
				matches: []string{"a{abc}"},
				fails:   []string{"a"},
			},
			{
				name:    "lazy quantifiers",
				expr:    `^a*?b??c+?$`,
				matches: []string{"c", "abc", "aaaccc"},
				fails:   []string{"ab", "d"},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				m, err := CompilePattern(tc.expr)
				if err != nil {
					t.Fatalf("CompilePattern(%q) err = %v, want nil", tc.expr, err)
				}
				for _, s := range tc.matches {
					if !m.MatchString(s) {
						t.Errorf("MatchString(%q, %q) = false, want true", tc.expr, s)
					}
				}
				for _, s := range tc.fails {
					if m.MatchString(s) {
						t.Errorf("MatchString(%q, %q) = true, want false", tc.expr, s)
					}
				}
			})
		}
	})

	t.Run("invalid patterns return ValidatePattern code", func(t *testing.T) {
		bad := []string{
			`(unclosed`,
			`trailing)`,
			`[unclosed`,
			`[z-a]`,
			`[a-\d]`,
			`[a\`,
			`*lead`,
			`+lead`,
			`?lead`,
			`a\`,
			`a{1001}`,
			`a{5,2}`,
			`a{1,1001}`,
		}
		for _, expr := range bad {
			_, err := CompilePattern(expr)
			if err == nil {
				t.Errorf("CompilePattern(%q) succeeded, want error", expr)
				continue
			}
			if code, ok := errcode.CodeOf(err); !ok || code != errcode.ValidatePattern {
				t.Errorf("CompilePattern(%q) code = (%q, %v), want (%q, true)", expr, code, ok, errcode.ValidatePattern)
			}
		}
	})

	t.Run("hostile and large input does not panic or stall", func(t *testing.T) {
		m, err := CompilePattern(`^(a+)+b$`)
		if err != nil {
			t.Fatalf("CompilePattern err = %v", err)
		}
		if m.MatchString(strings.Repeat("a", 64)) {
			t.Fatal("expected false for ReDoS input")
		}
		hostile := "\xc0\xaf\x00</script>\u2028\u2029" + strings.Repeat("x", 8192)
		if m.MatchString(hostile) {
			t.Fatal("expected false for hostile input")
		}
	})
}

func TestWasmFormAndAsyncValidationParity(t *testing.T) {
	type user struct {
		Name  string
		Email string
	}

	schema := NewSchema[user](
		Field("name", func(u user) string { return u.Name }, Required("required")),
		Field("email", func(u user) string { return u.Email }, Email("bad email")),
	)

	res := schema.Validate(user{Name: "", Email: "not-an-email"})
	if !res.HasErrors() {
		t.Fatal("expected invalid result")
	}
	if got := res["name"]; got != "required" {
		t.Fatalf("name error = %q, want %q", got, "required")
	}
	if got := res["email"]; got != "bad email" {
		t.Fatalf("email error = %q, want %q", got, "bad email")
	}

	// Verify async validation cancels stale in-flight check cleanly without time.Sleep.
	ctx, owner := rx.NewRootContext(context.Background())
	t.Cleanup(owner.Dispose)

	started := make(chan struct{})
	cancelled := make(chan struct{})
	doneSecond := make(chan struct{})
	av := NewAsyncValidator(ctx, 0)
	av.Register("email", func(vctx context.Context, s string) string {
		if s == "first" {
			close(started)
			<-vctx.Done()
			close(cancelled)
			return "stale"
		}
		defer close(doneSecond)
		return ""
	})

	av.Check("email", "first")
	<-started
	av.Check("email", "second")
	<-cancelled
	<-doneSecond
	if got := av.FieldError(rx.Untracked(), "email"); got != "" {
		t.Fatalf("stale error survived: %q, want empty", got)
	}
}
