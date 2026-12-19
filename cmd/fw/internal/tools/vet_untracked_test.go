package tools

import (
	"strings"
	"testing"
)

func TestCheckUntrackedBinding(t *testing.T) {
	const header = `package ui

import (
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

`
	tests := []struct {
		name      string
		src       string
		wantCount int
		wantCall  string // substring of the message
		wantPatch string // expected patch New text, empty for none
	}{
		{
			name:      "named_track_unused_peek",
			src:       `func A(item *rx.Signal[string]) h.Node { return h.Text(func(t *rx.Track) string { return item.Peek() }) }`,
			wantCount: 1, wantCall: ".Peek()", wantPatch: "Get(t)",
		},
		{
			name:      "blank_track_get_untracked",
			src:       `func A(sig *rx.Signal[string]) h.Node { return h.Text(func(_ *rx.Track) string { return sig.Get(rx.Untracked()) }) }`,
			wantCount: 1, wantCall: ".Get(rx.Untracked())",
		},
		{
			name:      "unnamed_track_peek_len",
			src:       `func A(l *rx.KeyedList[int, string]) h.Node { return h.Text(func(*rx.Track) string { _ = l.PeekLen(); return "" }) }`,
			wantCount: 1, wantCall: ".PeekLen()",
		},
		{
			name:      "show_condition_peek",
			src:       `func A(other *rx.Signal[bool]) { _ = h.Show(func(t *rx.Track) bool { return other.Peek() }) }`,
			wantCount: 1, wantCall: ".Peek()", wantPatch: "Get(t)",
		},
		{
			name:      "peek_key_and_at",
			src:       `func A(l *rx.KeyedList[int, string]) { _ = func(t *rx.Track) string { v, _ := l.Peek(1); return v }; _ = func(t *rx.Track) string { v, _ := l.PeekAt(0); return v } }`,
			wantCount: 2, wantCall: "(..)",
		},
		{
			name:      "one_diagnostic_per_closure",
			src:       `func A(a, b *rx.Signal[int]) { _ = func(t *rx.Track) int { return a.Peek() + b.Peek() } }`,
			wantCount: 1, wantCall: ".Peek()", wantPatch: "Get(t)",
		},
		{
			name:      "peek_only_inside_nested_literal_not_flagged",
			src:       `func A(a *rx.Signal[int]) { _ = func(t *rx.Track) int { go func() { _ = a.Peek() }(); return 1 } }`,
			wantCount: 0,
		},
		{
			name:      "uses_track_mixed_reads_ok",
			src:       `func A(a, b *rx.Signal[int]) { _ = func(t *rx.Track) int { return a.Get(t) + b.Peek() } }`,
			wantCount: 0,
		},
		{
			name:      "track_used_in_nested_literal_ok",
			src:       `func A(a, b *rx.Signal[int]) { _ = func(t *rx.Track) int { f := func() int { return a.Get(t) }; return f() + b.Peek() } }`,
			wantCount: 0,
		},
		{
			name:      "track_passed_along_ok",
			src:       `func A(a *rx.Signal[int]) { _ = func(t *rx.Track) int { return use(t) + a.Peek() } }; func use(*rx.Track) int { return 0 }`,
			wantCount: 0,
		},
		{
			name:      "no_untracked_read_ok",
			src:       `func A() { _ = func(t *rx.Track) int { return 1 } }`,
			wantCount: 0,
		},
		{
			name:      "other_signature_ok",
			src:       `func A(a *rx.Signal[int]) { _ = func() int { return a.Peek() }; _ = func(x int) int { return a.Peek() }; _ = func(t *rx.Track, n int) int { return a.Peek() }; _ = func(t rx.Track) int { return a.Peek() } }`,
			wantCount: 0,
		},
		{
			name:      "peek_with_wrong_arity_ok",
			src:       `type q struct{}; func (q) PeekLen(n int) int { return n }; func A(x q) { _ = func(t *rx.Track) int { return x.PeekLen(1) } }`,
			wantCount: 0,
		},
		{
			name:      "get_with_other_arg_ok",
			src:       `func A(m map[string]int, c interface{ Get(string) int }) { _ = func(_ *rx.Track) int { return c.Get("k") } }`,
			wantCount: 0,
		},
		{
			name:      "function_declaration_not_literal_ok",
			src:       `func bind(t *rx.Track, a *rx.Signal[int]) int { return a.Peek() }`,
			wantCount: 0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := header + tc.src + "\n"
			fset, f := parseVetSnippet(t, "ui/bind.go", src)
			diags := checkUntrackedBinding(fset, f, "ui/bind.go")
			if len(diags) != tc.wantCount {
				t.Fatalf("got %d diagnostics, want %d: %+v", len(diags), tc.wantCount, diags)
			}
			for _, d := range diags {
				if d.Code != "FW-VET-UNTRACKED-BINDING" || d.Severity != "warning" {
					t.Errorf("got code %q severity %q, want FW-VET-UNTRACKED-BINDING warning", d.Code, d.Severity)
				}
				if d.File != "ui/bind.go" || d.Line <= 0 {
					t.Errorf("invalid location: %+v", d)
				}
				if !strings.Contains(d.Message, tc.wantCall) || !strings.Contains(d.Message, "never update") {
					t.Errorf("got message %q, want it to name %q and say it never updates", d.Message, tc.wantCall)
				}
				if !strings.Contains(d.Hint, ".Get(t)") {
					t.Errorf("got hint %q, want .Get(t) advice", d.Hint)
				}
				switch {
				case tc.wantPatch == "" && d.Patch != nil:
					t.Errorf("got patch %+v, want none", d.Patch)
				case tc.wantPatch != "" && (d.Patch == nil || d.Patch.New != tc.wantPatch):
					t.Errorf("got patch %+v, want New %q", d.Patch, tc.wantPatch)
				}
			}
		})
	}

	t.Run("dot_import", func(t *testing.T) {
		src := `package ui

import . "github.com/monstercameron/GoWebFrameWerks/rx"

func A(s *Signal[int]) { _ = func(_ *Track) int { return s.Get(Untracked()) } }
`
		fset, f := parseVetSnippet(t, "ui/dot.go", src)
		diags := checkUntrackedBinding(fset, f, "ui/dot.go")
		if len(diags) != 1 || !strings.Contains(diags[0].Message, "Get(Untracked())") {
			t.Fatalf("got %+v, want 1 diagnostic naming Get(Untracked())", diags)
		}
	})

	t.Run("import_alias", func(t *testing.T) {
		src := `package ui

import reactive "github.com/monstercameron/GoWebFrameWerks/rx"

func A(s *reactive.Signal[int]) { _ = func(t *reactive.Track) int { return s.Peek() } }
`
		fset, f := parseVetSnippet(t, "ui/alias.go", src)
		if diags := checkUntrackedBinding(fset, f, "ui/alias.go"); len(diags) != 1 {
			t.Fatalf("got %d diagnostics, want 1: %+v", len(diags), diags)
		}
	})

	t.Run("file_without_rx_import_ignored", func(t *testing.T) {
		src := `package q

type Track struct{}

func A(p interface{ Peek() int }) { _ = func(t *Track) int { return p.Peek() } }
`
		fset, f := parseVetSnippet(t, "q/q.go", src)
		if diags := checkUntrackedBinding(fset, f, "q/q.go"); len(diags) != 0 {
			t.Fatalf("got %d diagnostics, want 0: %+v", len(diags), diags)
		}
	})

	t.Run("run_vet_reports_and_skips_tests", func(t *testing.T) {
		dir := t.TempDir()
		body := header + `func A(s *rx.Signal[string]) h.Node { return h.Text(func(t *rx.Track) string { return s.Peek() }) }` + "\n"
		writeTempGoFile(t, dir, "ui/bind.go", body)
		writeTempGoFile(t, dir, "ui/bind_test.go", body)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatalf("RunVet() err = %v", err)
		}
		if got := countCode(res, "FW-VET-UNTRACKED-BINDING"); got != 1 {
			t.Fatalf("got %d FW-VET-UNTRACKED-BINDING, want 1 (test file must be skipped): %+v", got, res.Diagnostics)
		}
		for _, d := range res.Diagnostics {
			if d.Code == "FW-VET-UNTRACKED-BINDING" && d.File != "ui/bind.go" {
				t.Errorf("got file %q, want ui/bind.go", d.File)
			}
		}
	})
}
