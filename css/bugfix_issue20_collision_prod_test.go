//go:build production

package css

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestBugfixIssue20CollisionProdFirstWinsSilently(t *testing.T) {
	const hash = "fw-0123456789abcdef"
	first := ".fw-0123456789abcdef{color:red}"
	second := ".fw-0123456789abcdef{color:blue}"
	s := NewSink()
	s.AddEntries([]view.StyleRuleEntry{{Hash: hash, Layer: "fw-base", CSS: first}})
	s.AddEntries([]view.StyleRuleEntry{{Hash: hash, Layer: "fw-base", CSS: second}})

	if got := s.Hashes(); len(got) != 1 || got[0] != hash {
		t.Fatalf("Hashes() = %v, want [%s]", got, hash)
	}
	out := s.Render()
	if !strings.Contains(out, "color:red") {
		t.Errorf("Render() lost the first-seen rule, got %q", out)
	}
	if strings.Contains(out, "color:blue") {
		t.Errorf("Render() kept the colliding second rule, got %q; want first-wins in production", out)
	}
}
