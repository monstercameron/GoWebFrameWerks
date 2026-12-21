package delve_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve"
)

// TestCodesAreDocumented checks that every code this package can return has a
// row in docs/error-codes.md, which is generated from internal/errcode.
func TestCodesAreDocumented(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	var doc []byte
	for d := dir; ; d = filepath.Dir(d) {
		if raw, err := os.ReadFile(filepath.Join(d, "docs", "error-codes.md")); err == nil {
			doc = raw
			break
		}
		if filepath.Dir(d) == d {
			t.Skip("docs/error-codes.md not found from the test directory")
		}
	}
	for _, code := range []string{
		delve.CodeDlvMissing, delve.CodeStart, delve.CodeTarget, delve.CodeLimit, delve.CodeUnknown, delve.CodeBreakpoint,
		delve.CodeRunning, delve.CodeExited, delve.CodeTimeout, delve.CodeRPC, delve.CodeEvalRefused, delve.CodeVSCode,
	} {
		if !strings.Contains(string(doc), "`"+code+"`") {
			t.Errorf("%s is missing from docs/error-codes.md", code)
		}
	}
}
