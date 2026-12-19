package content

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

// TestBugfixIssue14FrontmatterErrorsAreCoded covers #14 item 4: frontmatter
// parse failures carry a registered FW-* code and keep the line number.
func TestBugfixIssue14FrontmatterErrorsAreCoded(t *testing.T) {
	_, _, err := ParseFrontmatter("---\nno colon here\n---\nbody")
	if err == nil {
		t.Fatal("ParseFrontmatter error = nil, want a malformed-line error")
	}
	code, ok := errcode.CodeOf(err)
	if !ok || code != errcode.ContentFrontmatter {
		t.Fatalf("error code got (%q, %v), want %q", code, ok, errcode.ContentFrontmatter)
	}
	if !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("error %q, want the line number", err.Error())
	}
}
