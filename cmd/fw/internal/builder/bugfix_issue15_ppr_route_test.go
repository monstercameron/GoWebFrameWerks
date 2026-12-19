package builder

import "testing"

// TestBugfixIssue15HTMLRelPathToRouteCase covers #15 item 4: .HTML files found
// by the case-insensitive scan must map to the same routes as .html files.
func TestBugfixIssue15HTMLRelPathToRouteCase(t *testing.T) {
	cases := []struct {
		name, rel, want string
	}{
		{name: "lower root index", rel: "index.html", want: "/"},
		{name: "upper root index", rel: "INDEX.HTML", want: "/"},
		{name: "lower nested index", rel: "docs/index.html", want: "/docs"},
		{name: "upper nested page", rel: "docs/Page.HTML", want: "/docs/Page"},
		{name: "lower page", rel: "about.html", want: "/about"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := htmlRelPathToRoute(tc.rel); got != tc.want {
				t.Fatalf("htmlRelPathToRoute(%q) got %q, want %q", tc.rel, got, tc.want)
			}
		})
	}
}
