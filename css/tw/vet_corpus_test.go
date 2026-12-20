package tw_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css/tw"
)

// TestVetCorpusMatchesRuntime keeps fw vet's copy of the class grammar honest.
// cmd/fw is a separate module and cannot import this package, so its drift
// test checks vet against token lists recorded from this parser. This test
// checks the same lists against the parser itself: adding or removing a
// utility here without regenerating cmd/fw/internal/tools/testdata and
// updating vet's tables fails the root module's tests.
func TestVetCorpusMatchesRuntime(t *testing.T) {
	tests := []struct {
		name string
		file string
		want bool
	}{
		{name: "accepted", file: "tw_valid.txt", want: true},
		{name: "rejected", file: "tw_invalid.txt", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("..", "..", "cmd", "fw", "internal", "tools", "testdata", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			toks := strings.Fields(string(b))
			if len(toks) < 25 {
				t.Fatalf("got %d corpus tokens, want a real corpus", len(toks))
			}
			var drift []string
			for _, tok := range toks {
				if got := len(tw.ValidateClassList(tok)) == 0; got != tc.want {
					drift = append(drift, tok)
				}
			}
			if len(drift) > 0 {
				t.Errorf("css/tw accepts = %v disagrees with the recorded verdict for %d token(s): %s; regenerate cmd/fw/internal/tools/testdata and sync validateTWUtility in vet.go", tc.want, len(drift), strings.Join(drift, " "))
			}
		})
	}
}
