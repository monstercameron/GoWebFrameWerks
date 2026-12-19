package tools

import (
	"path/filepath"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// TestBugfixIssue15UpperCaseWasmSuffix covers #15 item 4: an upper-case .WASM
// suffix must be recognised and removed together with its case-folded test.
func TestBugfixIssue15UpperCaseWasmSuffix(t *testing.T) {
	cases := []struct{ in, want string }{
		{in: "App.wasm", want: "App"},
		{in: "App.WASM", want: "App"},
		{in: "App.Wasm", want: "App"},
		{in: "App.txt", want: "App.txt"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			if got := trimWasmSuffixFold(tc.in); got != tc.want {
				t.Fatalf("trimWasmSuffixFold(%q) got %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	got, err := resolveSymMapPath("", config.Config{}, filepath.FromSlash("out/App.WASM"))
	if err != nil {
		t.Fatalf("resolveSymMapPath: %v", err)
	}
	if want := filepath.FromSlash("out/App.sym.json"); got != want {
		t.Fatalf("resolveSymMapPath got %q, want %q", got, want)
	}
}
