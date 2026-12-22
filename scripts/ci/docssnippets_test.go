//go:build !js || !wasm

package main

import (
	"errors"
	"testing"
)

func TestExtractDocSnippets(t *testing.T) {
	doc := "intro\n```go\nfunc Frag() {}\n```\n\n```go\npackage main\n\nfunc main() {}\n```\n\n```bash\npackage main\n```\n\n```go\npackage lib\n```\n"
	got := extractDocSnippets("docs/x.md", doc)
	if len(got) != 2 {
		t.Fatalf("got %d snippets, want 2 (fragments and non-Go fences are skipped): %+v", len(got), got)
	}
	// Index counts every ```go fence in the file, fragments included, so the
	// allowlist keys stay put when a fragment is added above a whole file.
	if got[0].Index != 1 || got[0].File != "docs/x.md" {
		t.Fatalf("first snippet: got index %d file %q, want index 1 file docs/x.md", got[0].Index, got[0].File)
	}
	if got[1].Index != 2 {
		t.Fatalf("second snippet: got index %d, want 2", got[1].Index)
	}
	if got[1].Src != "package lib\n" {
		t.Fatalf("second snippet source: got %q", got[1].Src)
	}
}

func TestFirstVetError(t *testing.T) {
	tests := []struct {
		name string
		out  string
		err  error
		want string
	}{
		{name: "header line is skipped", out: "# docsnippet\nvet: ./snippet.go:9:10: undefined: Task\n", err: errors.New("exit status 1"), want: "vet: ./snippet.go:9:10: undefined: Task"},
		{name: "empty output falls back to the error", out: "", err: errors.New("exit status 1"), want: "exit status 1"},
		{name: "header only falls back to the error", out: "# docsnippet\n", err: errors.New("exit status 1"), want: "exit status 1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstVetError(tc.out, tc.err); got != tc.want {
				t.Fatalf("firstVetError() = %q, want %q", got, tc.want)
			}
		})
	}
}
