package css_test

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func TestMediaLengthQueries(t *testing.T) {
	tests := []struct{ name, got, want string }{
		{"width inclusive minimum", css.MediaWidthAtLeast(css.Rem(40)), "(min-width: 40rem)"},
		{"width exclusive minimum", css.MediaWidthGreaterThan(css.Px(640.5)), "(width > 640.5px)"},
		{"width inclusive maximum", css.MediaWidthAtMost(css.Px(800)), "(max-width: 800px)"},
		{"width exclusive maximum", css.MediaWidthLessThan(css.Rem(50)), "(width < 50rem)"},
		{"height inclusive minimum", css.MediaHeightAtLeast(css.Vh(30)), "(min-height: 30vh)"},
		{"height exclusive minimum", css.MediaHeightGreaterThan(css.Em(20)), "(height > 20em)"},
		{"height inclusive maximum", css.MediaHeightAtMost(css.Px(900)), "(max-height: 900px)"},
		{"height exclusive maximum", css.MediaHeightLessThan(css.Rem(60)), "(height < 60rem)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("got %q, want %q", tc.got, tc.want)
			}
		})
	}
}

func TestMediaAndComposition(t *testing.T) {
	query := css.MediaAnd(css.MediaWidthAtLeast(css.Rem(40)), css.MediaHeightLessThan(css.Px(900)))
	rule := css.Media(query, css.DisplayBlock())
	entries := rule.StyleEntries()
	if len(entries) != 1 || !strings.Contains(entries[0].CSS, "@media (min-width: 40rem) and (height < 900px)") {
		t.Fatalf("got %v, want composed width and height condition", entries)
	}
}

func TestMediaAndRejectsUnsafeConditionsWithCode(t *testing.T) {
	tests := []struct {
		name       string
		conditions []string
	}{
		{"no conditions", nil},
		{"empty condition", []string{""}},
		{"rule breakout", []string{"(min-width: 1px) { } body { color: red"}},
		{"unbalanced paren", []string{"(min-width: 1px"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				err, ok := recover().(error)
				if !ok {
					t.Fatal("got no error panic, want a coded rejection")
				}
				if code, ok := errcode.CodeOf(err); !ok || code != errcode.SecRawCSSEscape {
					t.Fatalf("got code (%q, %v), want (%q, true)", code, ok, errcode.SecRawCSSEscape)
				}
			}()
			_ = css.MediaAnd(tc.conditions...)
		})
	}
}

func TestMediaLengthRejectsInvalidUnits(t *testing.T) {
	for _, value := range []css.Length{"10%", "auto", "-1px", "calc(1px)", "1px; color:red"} {
		t.Run(string(value), func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("got no panic, want invalid length rejection")
				}
			}()
			_ = css.MediaWidthAtLeast(value)
		})
	}
}

func TestMediaRangeQueriesRenderInsideMediaRule(t *testing.T) {
	tests := []struct{ name, query, want string }{
		{"exclusive width below breakpoint", css.MediaWidthLessThan(css.Px(640)), "@media (width < 640px)"},
		{"exclusive width above breakpoint", css.MediaWidthGreaterThan(css.Px(640)), "@media (width > 640px)"},
		{"fractional width", css.MediaWidthAtLeast(css.Rem(40.25)), "@media (min-width: 40.25rem)"},
		{"compound width and height", css.MediaAnd(css.MediaWidthAtMost(css.Px(800)), css.MediaHeightGreaterThan(css.Vh(50))), "@media (max-width: 800px) and (height > 50vh)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries := css.Media(tc.query, css.DisplayBlock()).StyleEntries()
			if len(entries) != 1 || !strings.Contains(entries[0].CSS, tc.want) {
				t.Fatalf("got %v, want %q", entries, tc.want)
			}
		})
	}
}
