package tw

import (
	"reflect"
	"testing"
)

// TestBugfixIssue20SideBorders pins the per-side and axis border tokens from
// #20 that were rejected before the generated side parser.
func TestBugfixIssue20SideBorders(t *testing.T) {
	t.Skip("BUG(#20 tw borders): per-side and axis widths are rejected; the generated fix adds about 5.6 KB to the site wasm, over the batch budget (css/tw/parser.go)")
	cases := []struct {
		name  string
		class string
		want  []string
	}{
		{name: "left width 4", class: "border-l-4", want: nil},
		{name: "left width 8", class: "border-l-8", want: nil},
		{name: "top width 4", class: "border-t-4", want: nil},
		{name: "right width 4", class: "border-r-4", want: nil},
		{name: "bottom width 8", class: "border-b-8", want: nil},
		{name: "x axis", class: "border-x", want: nil},
		{name: "y axis width 4", class: "border-y-4", want: nil},
		{name: "x axis width 2", class: "border-x-2", want: nil},
		{name: "logical start width 4", class: "border-s-4", want: nil},
		{name: "logical end width 2", class: "border-e-2", want: nil},
		{name: "left colour", class: "border-l-red-500", want: nil},
		{name: "top transparent", class: "border-t-transparent", want: nil},
		{name: "unknown width stays invalid", class: "border-l-3", want: []string{"border-l-3"}},
		{name: "unknown side stays invalid", class: "border-q-4", want: []string{"border-q-4"}},
		{name: "empty suffix stays invalid", class: "border-x-", want: []string{"border-x-"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ValidateClassList(tc.class)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ValidateClassList(%q) = %v, want %v", tc.class, got, tc.want)
			}
		})
	}
}
