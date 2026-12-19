package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDocLintSkipsCLIRuleIDs checks that the rule ids of the CLI's own checks
// and codemods are not reported as unregistered framework error codes, while a
// code that is neither registered nor a rule id still is.
func TestDocLintSkipsCLIRuleIDs(t *testing.T) {
	root := t.TempDir()
	errDir := filepath.Join(root, "internal", "errcode")
	if err := os.MkdirAll(errDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	registry := "package errcode\n\nconst Known = \"FW-RX-KNOWN\"\n"
	if err := os.WriteFile(filepath.Join(errDir, "errcode.go"), []byte(registry), 0o644); err != nil {
		t.Fatalf("write registry: %v", err)
	}

	tests := []struct {
		name     string
		code     string
		wantDiag bool
	}{
		{name: "registered code", code: "FW-RX-KNOWN", wantDiag: false},
		{name: "update rule id", code: "FW-UPDATE-V16-NAMES", wantDiag: false},
		{name: "second update rule id", code: "FW-UPDATE-KEYEDLIST", wantDiag: false},
		{name: "vet rule id", code: "FW-VET-TW-CLASS", wantDiag: false},
		{name: "doc rule id", code: "FW-DOC-ERRCODE", wantDiag: false},
		{name: "unregistered code", code: "FW-RX-NOT-REGISTERED", wantDiag: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := filepath.Join(root, "doc.md")
			if err := os.WriteFile(doc, []byte("# Notes\n\nSee `"+tc.code+"`.\n"), 0o644); err != nil {
				t.Fatalf("write doc: %v", err)
			}
			res, err := RunDocLint(root, []string{doc})
			if err != nil {
				t.Fatalf("RunDocLint: %v", err)
			}
			got := false
			for _, d := range res.Diagnostics {
				if d.Code == "FW-DOC-ERRCODE" {
					got = true
				}
			}
			if got != tc.wantDiag {
				t.Errorf("FW-DOC-ERRCODE reported for %s: got %v, want %v", tc.code, got, tc.wantDiag)
			}
		})
	}
}
