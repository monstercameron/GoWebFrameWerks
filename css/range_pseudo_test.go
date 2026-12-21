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
		{"gecko progress", css.RangeProgressGecko(css.Width("12px")), "::-moz-range-progress"},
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

// A selector list that mixes vendor pseudo-elements is dropped whole by every
// engine, so each helper must compile to its own rule.
func TestRangePseudoRulesNeverShareASelectorList(t *testing.T) {
	s := css.Style(
		css.RangeThumbWebKit(css.Width("31px")),
		css.RangeTrackWebKit(css.Height("14px")),
		css.RangeThumbGecko(css.Width("31px")),
		css.RangeTrackGecko(css.Height("14px")),
		css.RangeProgressGecko(css.Bg("red")),
	)
	want := []string{
		"::-webkit-slider-thumb", "::-webkit-slider-runnable-track",
		"::-moz-range-thumb", "::-moz-range-track", "::-moz-range-progress",
	}
	entries := s.StyleEntries()
	if len(entries) != len(want) {
		t.Fatalf("got %d entries, want %d: %v", len(entries), len(want), entries)
	}
	for i, e := range entries {
		sel := e.CSS[:strings.Index(e.CSS, "{")]
		if strings.Contains(sel, ",") || strings.Count(sel, "::") != 1 || !strings.HasSuffix(sel, want[i]) {
			t.Errorf("entry %d selector %q, want a single selector ending in %q", i, sel, want[i])
		}
	}
}
