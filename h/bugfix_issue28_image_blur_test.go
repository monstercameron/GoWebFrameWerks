package h_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// TestBugfixIssue28ImageBlurPlaceholderOnlyAddsDataAttr pins what
// h.ImageBlurPlaceholder actually does: it adds the data-fw-blur attribute and
// nothing else. The framework applies no blur or progressive decode itself, so
// the attribute is only input for application CSS or script.
func TestBugfixIssue28ImageBlurPlaceholderOnlyAddsDataAttr(t *testing.T) {
	const blur = "data:image/png;base64,iVBORw0KGgo="
	plain := h.Image("/img/a.jpg", "A").(*view.ElementNode)
	withBlur := h.Image("/img/a.jpg", "A", h.ImageBlurPlaceholder(blur)).(*view.ElementNode)

	plainAttrs := elemAttrs(plain)
	blurAttrs := elemAttrs(withBlur)
	if got := blurAttrs["data-fw-blur"]; got != blur {
		t.Fatalf("data-fw-blur = got %q, want %q", got, blur)
	}
	for k, want := range plainAttrs {
		if got := blurAttrs[k]; got != want {
			t.Errorf("attribute %s = got %q, want %q (unchanged by ImageBlurPlaceholder)", k, got, want)
		}
	}
	if len(blurAttrs) != len(plainAttrs)+1 {
		t.Fatalf("attribute count = got %d, want %d (plain plus data-fw-blur)", len(blurAttrs), len(plainAttrs)+1)
	}
	if len(withBlur.Items) != len(plain.Items)+1 {
		t.Fatalf("item count = got %d, want %d (plain plus data-fw-blur)", len(withBlur.Items), len(plain.Items)+1)
	}
}
