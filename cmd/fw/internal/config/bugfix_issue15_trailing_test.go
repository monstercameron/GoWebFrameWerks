package config

import (
	"os"
	"path/filepath"
	"testing"
)

// bugfixIssue15WriteFile writes content to a fresh file under t.TempDir.
func bugfixIssue15WriteFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fw.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

// TestBugfixIssue15TrailingTokensRejected covers #15 item 1: a config file
// with data after the first JSON value must fail to load instead of silently
// ignoring the rest.
func TestBugfixIssue15TrailingTokensRejected(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr bool
	}{
		{name: "clean object", content: `{}`, wantErr: false},
		{name: "trailing whitespace", content: "{}\n\n  ", wantErr: false},
		{name: "second object", content: `{} {"junk":1}`, wantErr: true},
		{name: "garbage word", content: `{} garbage`, wantErr: true},
		{name: "closing brace", content: `{} }`, wantErr: true},
		{name: "closing bracket", content: `{} ]`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := bugfixIssue15WriteFile(t, tc.content)
			_, err := Load(path)
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Fatalf("Load error = %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

// TestBugfixIssue15MergeTrailingTokensRejected covers the same defect on the
// overlay path used by LoadProject.
func TestBugfixIssue15MergeTrailingTokensRejected(t *testing.T) {
	path := bugfixIssue15WriteFile(t, `{} garbage`)
	cfg := Default()
	if err := mergeJSONFile(path, &cfg); err == nil {
		t.Fatal("mergeJSONFile error = nil, want error for trailing data")
	}
}
