//go:build !js || !wasm

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// TestBugfixIssue25SSRLeadingNewline checks that server markup keeps the LF
// that the HTML parser would drop right after <pre>, <listing> or <textarea>,
// so the parsed text matches the client createElement path.
func TestBugfixIssue25SSRLeadingNewline(t *testing.T) {
	bindFoo := rx.New("\nfoo")
	tests := []struct {
		name string
		node h.Node
		want string
	}{
		{
			name: "pre leading LF is doubled",
			node: h.Pre(h.T("\nline1\nline2")),
			want: "<pre>\n\nline1\nline2</pre>",
		},
		{
			name: "pre only LF is doubled",
			node: h.Pre(h.T("\n")),
			want: "<pre>\n\n</pre>",
		},
		{
			name: "pre without leading LF is unchanged",
			node: h.Pre(h.T("line1\n")),
			want: "<pre>line1\n</pre>",
		},
		{
			name: "pre LF after a child element is unchanged",
			node: h.Pre(h.Span(h.T("a")), h.T("\nb")),
			want: "<pre><span>a</span>\nb</pre>",
		},
		{
			name: "listing leading LF is doubled",
			node: &view.ElementNode{Tag: "listing", Items: []view.Item{h.T("\nline1")}},
			want: "<listing>\n\nline1</listing>",
		},
		{
			name: "textarea static leading LF is doubled",
			node: h.Textarea(h.T("\nfoo")),
			want: "<textarea>\n\nfoo</textarea>",
		},
		{
			name: "textarea bound leading LF is doubled",
			node: h.Textarea(h.BindValue(bindFoo)),
			want: "<textarea data-fw=\"0\">\n\nfoo</textarea>",
		},
		{
			name: "non-raw element LF is unchanged",
			node: h.P(h.T("\nfoo")),
			want: "<p>\nfoo</p>",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := RenderNodeSSR(context.Background(), tc.node, nil, nil, nil)
			if !strings.HasPrefix(out, tc.want) {
				t.Fatalf("ssr html: got %q, want prefix %q", out, tc.want)
			}
		})
	}
}
