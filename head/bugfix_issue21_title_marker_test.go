//go:build !js || !wasm

package head_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestBugfixIssue21TitleMarkerRendered covers the server half of #21: a
// page-owned title is rendered with data-fw-head so the client can tell it
// apart from a <title> the document shell wrote.
func TestBugfixIssue21TitleMarkerRendered(t *testing.T) {
	c := head.NewCollector()
	c.Add(head.Title("Page A").(view.HeadDirective))
	rendered := c.RenderHTML()
	want := "<title data-fw-head>Page A</title>"
	if !strings.Contains(rendered, want) {
		t.Fatalf("RenderHTML() = %q, want it to contain %q", rendered, want)
	}
}
