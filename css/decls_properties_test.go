package css_test

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func TestDeclsAdditionalProperties(t *testing.T) {
	tests := []struct {
		name string
		decl string
	}{
		{name: "field sizing in sheet", decl: "field-sizing: content"},
		{name: "webkit touch callout in attribute selector", decl: "-webkit-touch-callout: default"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if got := recover(); got != nil {
					t.Fatalf("got panic %v, want successful declaration", got)
				}
			}()
			if tc.name == "webkit touch callout in attribute selector" {
				_ = css.Style(css.AttrSel(`[data-menu="open"]`, css.Decls(tc.decl)))
				return
			}
			_ = css.Style(css.Decls(tc.decl))
		})
	}
}
