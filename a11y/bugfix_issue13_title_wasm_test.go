//go:build js && wasm

package a11y

import (
	"syscall/js"
	"testing"
)

// TestBugfixIssue13DocumentTitleNonString covers #13 item 3: a missing title
// must not be read as the text "<undefined>".
func TestBugfixIssue13DocumentTitleNonString(t *testing.T) {
	cases := []struct {
		name string
		doc  js.Value
		want string
	}{
		{name: "string", doc: bugfixIssue13DocWithTitle("Orders"), want: "Orders"},
		{name: "undefined", doc: bugfixIssue13DocWithTitle(js.Undefined()), want: ""},
		{name: "null", doc: bugfixIssue13DocWithTitle(js.Null()), want: ""},
		{name: "missing", doc: js.Global().Get("Object").New(), want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := documentTitle(tc.doc); got != tc.want {
				t.Fatalf("documentTitle(%s) got %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

func bugfixIssue13DocWithTitle(v any) js.Value {
	o := js.Global().Get("Object").New()
	o.Set("title", v)
	return o
}
