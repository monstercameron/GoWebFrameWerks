package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The files under testdata/ are one shared corpus for the two implementations
// of the css/tw token grammar: the runtime parser in the root module (css/tw,
// which panics in development builds and drops tokens in production) and fw
// vet's validateTWClassToken. cmd/fw is a separate module that does not
// require the root module, so it cannot import css/tw even in a test. The
// verdicts were recorded from css/tw's ValidateClassList:
//
//	testdata/tw_valid.txt    tokens css/tw accepts
//	testdata/tw_invalid.txt  tokens css/tw rejects
//
// The root module's css/tw tests read the same files and fail when the runtime
// disagrees with a recorded verdict, so adding or removing a utility in css/tw
// without regenerating the corpus fails CI there. A failure in this test means
// validateTWUtility has drifted from the runtime: update vet's tables.
//
// To regenerate, classify the candidate tokens with css/tw.ValidateClassList
// and write the accepted and rejected ones back into the two files, one
// sorted token per line.
func readTWCorpus(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

func TestValidateTWClassTokenMatchesRuntimeParser(t *testing.T) {
	tests := []struct {
		name string
		file string
		want bool
	}{
		{name: "css_tw_accepts", file: "tw_valid.txt", want: true},
		{name: "css_tw_rejects", file: "tw_invalid.txt", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			toks := readTWCorpus(t, tc.file)
			if len(toks) < 25 {
				t.Fatalf("got %d corpus tokens, want a real corpus", len(toks))
			}
			var drift []string
			for _, tok := range toks {
				if _, _, got := validateTWClassToken(tok); got != tc.want {
					drift = append(drift, tok)
				}
			}
			if len(drift) > 0 {
				t.Errorf("got verdict != %v for %d token(s) (css/tw verdict is %v): %s", tc.want, len(drift), tc.want, strings.Join(drift, " "))
			}
		})
	}
}
