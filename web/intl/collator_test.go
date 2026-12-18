package intl_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/web/intl"
)

func TestCompareAndSortStrings(t *testing.T) {
	t.Run("numeric_order", func(t *testing.T) {
		if got := intl.Compare("en-US", "item2", "item10", intl.CollatorOptions{Numeric: true}); got >= 0 {
			t.Fatalf("Compare(item2, item10, Numeric:true) = %d, want < 0", got)
		}
		if got := intl.Compare("en-US", "item2", "item10", intl.CollatorOptions{Numeric: false}); got <= 0 {
			t.Fatalf("Compare(item2, item10, Numeric:false) = %d, want > 0", got)
		}
		items := []string{"item10", "item2", "item1", "item20", "item3"}
		intl.SortStrings("en-US", items, intl.CollatorOptions{Numeric: true})
		want := []string{"item1", "item2", "item3", "item10", "item20"}
		if !slices.Equal(items, want) {
			t.Fatalf("SortStrings numeric: got %v, want %v", items, want)
		}
	})

	t.Run("case_insensitive_base", func(t *testing.T) {
		opts := intl.CollatorOptions{Sensitivity: "base"}
		if got := intl.Compare("en-US", "apple", "APPLE", opts); got != 0 {
			t.Fatalf("Compare(apple, APPLE, base) = %d, want 0", got)
		}
		if got := intl.Compare("en-US", "cafe", "café", opts); got != 0 {
			t.Fatalf("Compare(cafe, café, base) = %d, want 0", got)
		}
		items := []string{"Banana", "apple", "cherry", "Apricot"}
		intl.SortStrings("en-US", items, opts)
		want := []string{"apple", "Apricot", "Banana", "cherry"}
		if !slices.Equal(items, want) {
			t.Fatalf("SortStrings case-insensitive: got %v, want %v", items, want)
		}
	})

	t.Run("sensitivity_accent_and_case", func(t *testing.T) {
		if got := intl.Compare("en-US", "cafe", "café", intl.CollatorOptions{Sensitivity: "accent"}); got == 0 {
			t.Fatalf("Compare(cafe, café, accent) = 0, want non-zero")
		}
		if got := intl.Compare("en-US", "cafe", "CAFE", intl.CollatorOptions{Sensitivity: "accent"}); got != 0 {
			t.Fatalf("Compare(cafe, CAFE, accent) = %d, want 0", got)
		}
		if got := intl.Compare("en-US", "cafe", "café", intl.CollatorOptions{Sensitivity: "case"}); got != 0 {
			t.Fatalf("Compare(cafe, café, case) = %d, want 0", got)
		}
		if got := intl.Compare("en-US", "a", "A", intl.CollatorOptions{Sensitivity: "case", CaseFirst: "upper"}); got <= 0 {
			t.Fatalf("Compare(a, A, CaseFirst:upper) = %d, want > 0", got)
		}
		if got := intl.Compare("en-US", "a", "A", intl.CollatorOptions{Sensitivity: "case", CaseFirst: "lower"}); got >= 0 {
			t.Fatalf("Compare(a, A, CaseFirst:lower) = %d, want < 0", got)
		}
	})

	t.Run("ignore_punctuation", func(t *testing.T) {
		opts := intl.CollatorOptions{IgnorePunctuation: true, Sensitivity: "base"}
		if got := intl.Compare("en-US", "a-b", "ab", opts); got != 0 {
			t.Fatalf("Compare(a-b, ab, IgnorePunctuation) = %d, want 0", got)
		}
	})
}

func TestFormatList(t *testing.T) {
	tests := []struct {
		name     string
		items    []string
		listType intl.ListType
		style    intl.ListStyle
		want     string
	}{
		// 0 items
		{name: "empty_conjunction", items: nil, listType: intl.ListConjunction, style: intl.ListLong, want: ""},
		{name: "empty_disjunction", items: []string{}, listType: intl.ListDisjunction, style: intl.ListLong, want: ""},
		{name: "empty_unit", items: nil, listType: intl.ListUnit, style: intl.ListShort, want: ""},
		// 1 item
		{name: "one_conjunction", items: []string{"Go"}, listType: intl.ListConjunction, style: intl.ListLong, want: "Go"},
		{name: "one_disjunction", items: []string{"Go"}, listType: intl.ListDisjunction, style: intl.ListLong, want: "Go"},
		{name: "one_unit", items: []string{"5 kg"}, listType: intl.ListUnit, style: intl.ListNarrow, want: "5 kg"},
		// 2 items
		{name: "two_conjunction_long", items: []string{"Go", "Wasm"}, listType: intl.ListConjunction, style: intl.ListLong, want: "Go and Wasm"},
		{name: "two_conjunction_short", items: []string{"Go", "Wasm"}, listType: intl.ListConjunction, style: intl.ListShort, want: "Go & Wasm"},
		{name: "two_conjunction_narrow", items: []string{"Go", "Wasm"}, listType: intl.ListConjunction, style: intl.ListNarrow, want: "Go, Wasm"},
		{name: "two_disjunction_long", items: []string{"Go", "Wasm"}, listType: intl.ListDisjunction, style: intl.ListLong, want: "Go or Wasm"},
		{name: "two_unit_long", items: []string{"5 ft", "10 in"}, listType: intl.ListUnit, style: intl.ListLong, want: "5 ft, 10 in"},
		{name: "two_unit_narrow", items: []string{"5 ft", "10 in"}, listType: intl.ListUnit, style: intl.ListNarrow, want: "5 ft 10 in"},
		// 3+ items
		{name: "three_conjunction_long", items: []string{"A", "B", "C"}, listType: intl.ListConjunction, style: intl.ListLong, want: "A, B, and C"},
		{name: "three_conjunction_short", items: []string{"A", "B", "C"}, listType: intl.ListConjunction, style: intl.ListShort, want: "A, B, & C"},
		{name: "three_conjunction_narrow", items: []string{"A", "B", "C"}, listType: intl.ListConjunction, style: intl.ListNarrow, want: "A, B, C"},
		{name: "three_disjunction_long", items: []string{"A", "B", "C"}, listType: intl.ListDisjunction, style: intl.ListLong, want: "A, B, or C"},
		{name: "three_unit_long", items: []string{"1 hr", "2 min", "3 sec"}, listType: intl.ListUnit, style: intl.ListLong, want: "1 hr, 2 min, 3 sec"},
		{name: "three_unit_narrow", items: []string{"1 hr", "2 min", "3 sec"}, listType: intl.ListUnit, style: intl.ListNarrow, want: "1 hr 2 min 3 sec"},
		// Defaults
		{name: "defaults", items: []string{"red", "green", "blue"}, listType: "", style: "", want: "red, green, and blue"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := intl.FormatList("en-US", tc.items, tc.listType, tc.style); got != tc.want {
				t.Fatalf("FormatList(%v, %q, %q) = %q, want %q", tc.items, tc.listType, tc.style, got, tc.want)
			}
		})
	}
}

func TestSegment(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		if got := intl.Segment("en-US", "", intl.GranularityGrapheme); len(got) != 0 {
			t.Fatalf("Segment empty = %v, want empty", got)
		}
	})

	t.Run("grapheme", func(t *testing.T) {
		// Includes ASCII, decomposed combining acute accent, and ZWJ family emoji.
		text := "ae\u0301👨‍👩‍👧!"
		got := intl.Segment("en-US", text, intl.GranularityGrapheme)
		want := []string{"a", "e\u0301", "👨‍👩‍👧", "!"}
		if !slices.Equal(got, want) {
			t.Fatalf("Segment(grapheme) = %q, want %q", got, want)
		}
		if strings.Join(got, "") != text {
			t.Fatalf("grapheme segments do not reconstruct original text")
		}
	})

	t.Run("word", func(t *testing.T) {
		text := "Hello, world! It's 3.14."
		got := intl.Segment("en-US", text, intl.GranularityWord)
		want := []string{"Hello", ",", " ", "world", "!", " ", "It's", " ", "3.14", "."}
		if !slices.Equal(got, want) {
			t.Fatalf("Segment(word) = %q, want %q", got, want)
		}
		if strings.Join(got, "") != text {
			t.Fatalf("word segments do not reconstruct original text")
		}
	})

	t.Run("sentence", func(t *testing.T) {
		text := "Hello world. Pi is 3.14! How are you? Great."
		got := intl.Segment("en-US", text, intl.GranularitySentence)
		want := []string{"Hello world. ", "Pi is 3.14! ", "How are you? ", "Great."}
		if !slices.Equal(got, want) {
			t.Fatalf("Segment(sentence) = %q, want %q", got, want)
		}
		if strings.Join(got, "") != text {
			t.Fatalf("sentence segments do not reconstruct original text")
		}
	})
}
