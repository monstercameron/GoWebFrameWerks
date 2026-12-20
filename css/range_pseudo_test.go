package css_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
)

func TestRangePseudoRulesUseSeparateBrowserSelectors(t *testing.T) {
	tests := []struct {
		name string
		rule css.Rule
		want string
	}{
		{"webkit thumb", css.RangeThumbWebKit(css.Width("12px")), "::-webkit-slider-thumb"},
		{"webkit track", css.RangeTrackWebKit(css.Width("12px")), "::-webkit-slider-runnable-track"},
		{"gecko thumb", css.RangeThumbGecko(css.Width("12px")), "::-moz-range-thumb"},
		{"gecko track", css.RangeTrackGecko(css.Width("12px")), "::-moz-range-track"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries := css.Style(tc.rule).StyleEntries()
			if len(entries) != 1 || !strings.Contains(entries[0].CSS, tc.want) {
				t.Fatalf("got %v, want one entry containing %q", entries, tc.want)
			}
		})
	}
}
