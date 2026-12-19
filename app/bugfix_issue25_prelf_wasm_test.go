//go:build js && wasm

package app

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// TestBugfixIssue25PreLeadingNewline checks that the fast HTML mount keeps the
// first LF of <pre> text. The HTML parser drops one LF directly after <pre>,
// so the serialised markup must carry an extra one for the DOM text to match
// the createElement path and SSR.
func TestBugfixIssue25PreLeadingNewline(t *testing.T) {
	tests := []struct {
		name string
		node func() h.Node
		want string
	}{
		{
			name: "leading LF is doubled",
			node: func() h.Node { return h.Pre(h.T("\nline1\nline2")) },
			want: "<pre>\n\nline1\nline2</pre>",
		},
		{
			name: "only LF is doubled",
			node: func() h.Node { return h.Pre(h.T("\n")) },
			want: "<pre>\n\n</pre>",
		},
		{
			name: "no leading LF is unchanged",
			node: func() h.Node { return h.Pre(h.T("line1\n")) },
			want: "<pre>line1\n</pre>",
		},
		{
			name: "LF after a child element is unchanged",
			node: func() h.Node { return h.Pre(h.Span(h.T("a")), h.T("\nb")) },
			want: "<pre><span>a</span>\nb</pre>",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, rt := bugfixAppDOMSetup(t, true)
			bugfixAppDOMMount(t, m, rt, h.Div(tc.node()))
			html := strings.Join(m.mountedHTML, "")
			if !strings.Contains(html, tc.want) {
				t.Fatalf("mounted html: got %q, want it to contain %q", html, tc.want)
			}
		})
	}
}
