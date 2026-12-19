package validate_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/validate"
)

func TestBugfixIssue19CompilePatternRejectsUnsupportedSyntax(t *testing.T) {
	tests := []struct {
		name    string
		expr    string
		wantErr bool
	}{
		{name: "word boundary", expr: `\bfoo\b`, wantErr: true},
		{name: "non-word boundary", expr: `\B`, wantErr: true},
		{name: "absolute start", expr: `\Afoo`, wantErr: true},
		{name: "absolute end", expr: `foo\z`, wantErr: true},
		{name: "end before newline", expr: `foo\Z`, wantErr: true},
		{name: "hex escape", expr: `\x41`, wantErr: true},
		{name: "unicode class", expr: `\p{L}+`, wantErr: true},
		{name: "negated unicode class", expr: `\P{L}`, wantErr: true},
		{name: "escape letter", expr: `\e`, wantErr: true},
		{name: "backreference digit", expr: `(a)\1`, wantErr: true},
		{name: "octal digit", expr: `\0`, wantErr: true},
		{name: "posix class", expr: `[[:alpha:]]`, wantErr: true},
		{name: "class word boundary", expr: `[\b]`, wantErr: true},
		{name: "class hex escape", expr: `[\x41]`, wantErr: true},
		{name: "class unicode escape", expr: `[\p{L}]`, wantErr: true},
		{name: "non-ascii escape", expr: `\é`, wantErr: true},
		{name: "literal escaped punctuation", expr: `\.\-\[\]\\`, wantErr: false},
		{name: "escaped underscore", expr: `\_`, wantErr: false},
		{name: "documented shorthand", expr: `\d\D\w\W\s\S`, wantErr: false},
		{name: "control escapes", expr: `\t\n\r\f\v`, wantErr: false},
		{name: "class with escaped dash", expr: `[\-a]`, wantErr: false},
		{name: "literal bracket inside class", expr: `[[]`, wantErr: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validate.CompilePattern(tc.expr)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("CompilePattern(%q): got nil error, want %s", tc.expr, errcode.ValidatePattern)
				}
				if code, ok := errcode.CodeOf(err); !ok || code != errcode.ValidatePattern {
					t.Fatalf("CompilePattern(%q): got code %q (ok=%v), want %s", tc.expr, code, ok, errcode.ValidatePattern)
				}
				return
			}
			if err != nil {
				t.Fatalf("CompilePattern(%q): got error %v, want nil", tc.expr, err)
			}
		})
	}
}

func TestBugfixIssue19PatternStringRejectsUnsupportedSyntaxAtValidation(t *testing.T) {
	rule := validate.PatternString(`\bfoo\b`, "bad slug")
	if got := rule("bfoob"); got != "bad slug" {
		t.Fatalf("PatternString(\\bfoo\\b) on \"bfoob\": got %q, want %q", got, "bad slug")
	}
}

func TestBugfixIssue19PatternControlEscapesMatch(t *testing.T) {
	tests := []struct {
		name  string
		expr  string
		input string
		want  bool
	}{
		{name: "form feed", expr: `^\f$`, input: "\f", want: true},
		{name: "vertical tab", expr: `^\v$`, input: "\v", want: true},
		{name: "escaped dot is literal", expr: `^a\.b$`, input: "a.b", want: true},
		{name: "escaped dot rejects other char", expr: `^a\.b$`, input: "axb", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := validate.CompilePattern(tc.expr)
			if err != nil {
				t.Fatalf("CompilePattern(%q): got error %v, want nil", tc.expr, err)
			}
			if got := m.MatchString(tc.input); got != tc.want {
				t.Fatalf("MatchString(%q) on %q: got %v, want %v", tc.expr, tc.input, got, tc.want)
			}
		})
	}
}
