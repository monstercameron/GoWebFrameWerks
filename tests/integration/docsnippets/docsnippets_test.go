//go:build !js || !wasm

package docsnippets_test

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var (
	sharedEnvOnce sync.Once
	sharedEnv     *moduleEnv
	sharedEnvErr  error
)

func getModuleEnv(root string) (*moduleEnv, error) {
	sharedEnvOnce.Do(func() {
		sharedEnv, sharedEnvErr = newModuleEnv(root)
	})
	return sharedEnv, sharedEnvErr
}

func loadAllowlist(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}
		}
		t.Fatalf("open allowlist %s: %v", path, err)
	}
	t.Cleanup(func() { _ = f.Close() })

	entries := make(map[string]string)
	sc := bufio.NewScanner(f)
	lineNum := 0
	for sc.Scan() {
		lineNum++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, reason, _ := strings.Cut(line, "#")
		key = strings.TrimSpace(key)
		reason = strings.TrimSpace(reason)
		if key == "" {
			continue
		}
		if _, dup := entries[key]; dup {
			t.Fatalf("allowlist %s:%d: duplicate entry %q", path, lineNum, key)
		}
		entries[key] = reason
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan allowlist %s: %v", path, err)
	}
	return entries
}

func TestDocSnippets(t *testing.T) {
	root, err := findRepoRoot()
	if err != nil {
		t.Fatalf("findRepoRoot() failed: %v", err)
	}

	files, err := discoverDocFiles(root)
	if err != nil {
		t.Fatalf("discoverDocFiles() failed: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("discoverDocFiles() returned 0 files, want >= 1")
	}

	env, err := getModuleEnv(root)
	if err != nil {
		t.Fatalf("getModuleEnv() failed: %v", err)
	}

	allowlist := loadAllowlist(t, "allowlist.txt")
	seenFailures := make(map[string]bool)

	var snippets []snippet
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		snippets = append(snippets, extractSnippets(rel, string(data))...)
	}
	if len(snippets) == 0 {
		t.Fatal("extractSnippets() found 0 Go snippets, want >= 1")
	}

	var passed, skipped, allowlisted, unexpected int
	for _, s := range snippets {
		key := s.key()
		t.Run(key, func(t *testing.T) {
			res := env.checkSnippet(s)
			if res.Mode == "skipped" {
				skipped++
				t.Logf("skipped %s (%s)", key, s.SkipReason)
				return
			}
			if len(res.Errors) == 0 {
				passed++
				if reason, ok := allowlist[key]; ok {
					t.Logf("STALE allowlist entry %s (%s): snippet now passes", key, reason)
				}
				return
			}

			seenFailures[key] = true
			var msg strings.Builder
			fmt.Fprintf(&msg, "%s [mode=%s target=%s] failed with %d error(s):", key, res.Mode, res.Target, len(res.Errors))
			for _, e := range res.Errors {
				fmt.Fprintf(&msg, "\n  %s", e.String())
			}

			if reason, ok := allowlist[key]; ok {
				allowlisted++
				t.Logf("ALLOWLISTED (%s): %s", reason, msg.String())
				return
			}
			unexpected++
			t.Errorf("%s", msg.String())
		})
	}

	for key, reason := range allowlist {
		if !seenFailures[key] {
			t.Logf("STALE allowlist entry %s (%s): no longer failing or snippet moved", key, reason)
		}
	}

	t.Logf("summary: files=%d snippets=%d passed=%d skipped=%d allowlisted=%d unexpected=%d",
		len(files), len(snippets), passed, skipped, allowlisted, unexpected)
}

func TestExtractSnippets(t *testing.T) {
	cases := []struct {
		name string
		md   string
		want []snippet
	}{
		{
			name: "basic backtick go block",
			md:   "# Title\n\n```go\npackage main\nfunc main() {}\n```\n",
			want: []snippet{
				{File: "doc.md", Line: 3, CodeLine: 4, Info: "go", Code: "package main\nfunc main() {}"},
			},
		},
		{
			name: "tilde fence and crlf",
			md:   "Intro\r\n~~~go\r\nx := 1\r\n~~~\r\n",
			want: []snippet{
				{File: "doc.md", Line: 2, CodeLine: 3, Info: "go", Code: "x := 1"},
			},
		},
		{
			name: "skips non-go fence",
			md:   "```bash\necho hi\n```\n```go\nvar a = 1\n```\n",
			want: []snippet{
				{File: "doc.md", Line: 4, CodeLine: 5, Info: "go", Code: "var a = 1"},
			},
		},
		{
			name: "marks pseudo info string skipped",
			md:   "```go pseudo\nfoo bar baz\n```\n",
			want: []snippet{
				{File: "doc.md", Line: 1, CodeLine: 2, Info: "go pseudo", Code: "foo bar baz", SkipReason: "fence info marker: pseudo"},
			},
		},
		{
			name: "marks html comment skipped",
			md:   "<!-- docsnippets:skip conceptual example -->\n\n```go\nui.UseState(0)\n```\n",
			want: []snippet{
				{File: "doc.md", Line: 3, CodeLine: 4, Info: "go", Code: "ui.UseState(0)", SkipReason: "html comment marker: docsnippets:skip"},
			},
		},
		{
			name: "nested backtick inside longer fence",
			md:   "````go\nvar s = \"```\"\n````\n",
			want: []snippet{
				{File: "doc.md", Line: 1, CodeLine: 2, Info: "go", Code: "var s = \"```\""},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractSnippets("doc.md", tc.md)
			if len(got) != len(tc.want) {
				t.Fatalf("len(extractSnippets) got %d, want %d (%+v)", len(got), len(tc.want), got)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("snippet[%d] got %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestWrapSnippet(t *testing.T) {
	pkgByName := map[string]string{
		"rx": "example.com/mod/rx",
		"h":  "example.com/mod/h",
	}

	cases := []struct {
		name           string
		code           string
		wantMode       string
		wantContains   []string
		wantNotContain []string
	}{
		{
			name:           "complete file untouched",
			code:           "package foo\nfunc Bar() {}",
			wantMode:       "file",
			wantContains:   []string{"package foo\nfunc Bar() {}"},
			wantNotContain: []string{"package snippet"},
		},
		{
			name:           "declaration fragment injects referenced imports",
			code:           "func Demo(ctx context.Context) h.Node { return h.T(\"hi\") }",
			wantMode:       "decls",
			wantContains:   []string{"package snippet", `"context"`, `"example.com/mod/h"`},
			wantNotContain: []string{`"example.com/mod/rx"`},
		},
		{
			name:           "statement fragment wraps inside _snippet",
			code:           "c := rx.New(0)\n_ = c",
			wantMode:       "stmts",
			wantContains:   []string{"func _snippet(ctx context.Context)", `"context"`, `"example.com/mod/rx"`},
			wantNotContain: []string{`"example.com/mod/h"`},
		},
		{
			name:           "shadowed local var not treated as package",
			code:           "h := myObj{}\n_ = h.Field",
			wantMode:       "stmts",
			wantNotContain: []string{`"example.com/mod/h"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, gotMode := wrapSnippet(snippet{File: "a.md", Line: 1, CodeLine: 2, Code: tc.code}, pkgByName)
			if gotMode != tc.wantMode {
				t.Errorf("mode got %q, want %q", gotMode, tc.wantMode)
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(got, sub) {
					t.Errorf("wrapped snippet missing %q:\n%s", sub, got)
				}
			}
			for _, sub := range tc.wantNotContain {
				if strings.Contains(got, sub) {
					t.Errorf("wrapped snippet unexpectedly contains %q:\n%s", sub, got)
				}
			}
		})
	}
}

func TestLoadAllowlist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "allowlist.txt")
	content := strings.Join([]string{
		"# Header comment",
		"",
		"docs/a.md:10 # undefined symbol",
		"README.md:85",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp allowlist: %v", err)
	}

	got := loadAllowlist(t, path)
	want := map[string]string{
		"docs/a.md:10": "undefined symbol",
		"README.md:85": "",
	}
	if len(got) != len(want) {
		t.Fatalf("len(allowlist) got %d, want %d", len(got), len(want))
	}
	for k, wantVal := range want {
		gotVal, ok := got[k]
		if !ok {
			t.Errorf("missing key %q", k)
			continue
		}
		if gotVal != wantVal {
			t.Errorf("allowlist[%q] got %q, want %q", k, gotVal, wantVal)
		}
	}
}

func TestCheckSnippet(t *testing.T) {
	root, err := findRepoRoot()
	if err != nil {
		t.Fatalf("findRepoRoot() failed: %v", err)
	}
	env, err := getModuleEnv(root)
	if err != nil {
		t.Fatalf("getModuleEnv() failed: %v", err)
	}

	cases := []struct {
		name       string
		s          snippet
		wantMode   string
		wantErrSub string
	}{
		{
			name:     "valid fragment passes",
			s:        snippet{File: "sample.md", Line: 10, CodeLine: 11, Info: "go", Code: "c := rx.New(1)\n_ = c"},
			wantMode: "stmts",
		},
		{
			name:       "undefined symbol reports file and line",
			s:          snippet{File: "sample.md", Line: 20, CodeLine: 21, Info: "go", Code: "rx.NoSuchSymbol()"},
			wantMode:   "stmts",
			wantErrSub: "sample.md:21: undefined: rx.NoSuchSymbol",
		},
		{
			name:     "pseudo-code block is skipped",
			s:        snippet{File: "sample.md", Line: 30, CodeLine: 31, Info: "go pseudo", Code: "not valid go {{{", SkipReason: "fence info marker: pseudo"},
			wantMode: "skipped",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := env.checkSnippet(tc.s)
			if res.Mode != tc.wantMode {
				t.Errorf("mode got %q, want %q", res.Mode, tc.wantMode)
			}
			if tc.wantErrSub == "" {
				if len(res.Errors) != 0 {
					t.Errorf("errors got %v, want none", res.Errors)
				}
				return
			}
			var joined strings.Builder
			for _, e := range res.Errors {
				joined.WriteString(e.String())
				joined.WriteByte('\n')
			}
			if !strings.Contains(joined.String(), tc.wantErrSub) {
				t.Errorf("errors got %q, want substring %q", joined.String(), tc.wantErrSub)
			}
		})
	}
}
