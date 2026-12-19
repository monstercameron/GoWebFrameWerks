package tools

import (
	"testing"
)

// bugfixIssue15ConvertNoPanic runs ConvertMarkup and reports any panic as a
// test failure naming the input.
func bugfixIssue15ConvertNoPanic(t *testing.T, src string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("ConvertMarkup(%q) panicked: %v", src, r)
		}
	}()
	_, _ = ConvertMarkup("x.html", src)
}

// TestBugfixIssue15ConvertMarkupTruncatedInputs covers #15 item 2: every prefix
// of a markup sample, including ones that end inside a tag, must convert
// without a panic.
func TestBugfixIssue15ConvertMarkupTruncatedInputs(t *testing.T) {
	const sample = `<div class="a" id='b'><p>{count}</p><input disabled/></div>`
	cases := []string{"<", "<a", "<div class=", "x <", "</", "<!-"}
	for i := 1; i <= len(sample); i++ {
		cases = append(cases, sample[:i])
	}
	for _, src := range cases {
		t.Run(src, func(t *testing.T) {
			bugfixIssue15ConvertNoPanic(t, src)
		})
	}
}
