package sanitize

import "testing"

// TestDefaultPolicyAllowlist pins every tag and attribute DefaultPolicy permits.
func TestDefaultPolicyAllowlist(t *testing.T) {
	pol := DefaultPolicy()
	tags := []string{
		"p", "br", "hr", "b", "i", "strong", "em", "u", "s", "code", "pre", "blockquote", "mark", "small",
		"h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "li", "a", "span", "div",
		"table", "thead", "tbody", "tfoot", "tr", "th", "td", "img",
	}
	for _, tag := range tags {
		t.Run("tag "+tag, func(t *testing.T) {
			if !pol.AllowedTags[tag] {
				t.Errorf("AllowedTags[%q] = false, want true", tag)
			}
		})
	}
	attrs := []string{"href", "src", "srcset", "alt", "title", "rel", "target", "colspan", "rowspan", "width", "height"}
	for _, attr := range attrs {
		t.Run("attr "+attr, func(t *testing.T) {
			if !pol.AllowedAttrs[attr] {
				t.Errorf("AllowedAttrs[%q] = false, want true", attr)
			}
		})
	}
	if got, want := len(pol.AllowedTags), len(tags); got != want {
		t.Errorf("len(AllowedTags) = %d, want %d", got, want)
	}
	if got, want := len(pol.AllowedAttrs), len(attrs); got != want {
		t.Errorf("len(AllowedAttrs) = %d, want %d", got, want)
	}
}
