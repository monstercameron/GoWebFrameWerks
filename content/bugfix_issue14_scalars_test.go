package content

import (
	"math"
	"testing"
)

// TestBugfixIssue14NonFiniteScalarsStayStrings covers #14 item 6: NaN and
// infinities are not numbers in the frontmatter subset and must stay strings.
func TestBugfixIssue14NonFiniteScalarsStayStrings(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  any
	}{
		{name: "NaN", value: "NaN", want: "NaN"},
		{name: "plus Inf", value: "+Inf", want: "+Inf"},
		{name: "minus Inf", value: "-Inf", want: "-Inf"},
		{name: "infinity word", value: "infinity", want: "infinity"},
		{name: "finite float", value: "2.5", want: 2.5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fm, _, err := ParseFrontmatter("---\nv: " + tc.value + "\n---\nbody")
			if err != nil {
				t.Fatalf("ParseFrontmatter error = %v", err)
			}
			got := fm["v"]
			if f, ok := got.(float64); ok && math.IsNaN(f) {
				t.Fatalf("value parsed as NaN, want %v", tc.want)
			}
			if got != tc.want {
				t.Fatalf("value got %#v, want %#v", got, tc.want)
			}
		})
	}
}

// TestBugfixIssue14QuotedListItemTrailingText covers #14 item 5: text after a
// quoted list item's closing quote is an error, not dropped.
func TestBugfixIssue14QuotedListItemTrailingText(t *testing.T) {
	cases := []struct {
		name    string
		item    string
		wantErr bool
	}{
		{name: "trailing junk", item: `- "a" junk`, wantErr: true},
		{name: "trailing comment", item: `- "a" # note`, wantErr: false},
		{name: "plain", item: `- "a"`, wantErr: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ParseFrontmatter("---\nlist:\n  " + tc.item + "\n---\nbody")
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Fatalf("ParseFrontmatter(%q) error = %v, want error %v", tc.item, err, tc.wantErr)
			}
		})
	}
}
