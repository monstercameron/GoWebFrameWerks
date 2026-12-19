package tw

import (
	"reflect"
	"testing"
)

// TestBugfixIssue20TabularNums pins the tabular-nums utility from #20, which
// css/tw did not recognise.
func TestBugfixIssue20TabularNums(t *testing.T) {
	cases := []struct {
		name  string
		class string
		want  []string
	}{
		{name: "tabular-nums is accepted", class: "tabular-nums", want: nil},
		{name: "tabular-nums among other classes", class: "font-bold tabular-nums", want: nil},
		{name: "misspelt utility stays invalid", class: "tabular-num", want: []string{"tabular-num"}},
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
