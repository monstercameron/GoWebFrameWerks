package intl

import (
	"reflect"
	"testing"
)

// TestSegmentWordsKeepsDecimalNumbers checks that a decimal point or comma
// between two digits stays inside one word segment, and that a comma or dot
// next to a space does not.
func TestSegmentWordsKeepsDecimalNumbers(t *testing.T) {
	got := segmentWords("pi is 3.14 or 2,5 units. end,ok")
	want := []string{"pi", " ", "is", " ", "3.14", " ", "or", " ", "2,5", " ", "units", ".", " ", "end", ",", "ok"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("segmentWords = %q, want %q", got, want)
	}
}

// TestSegmentWordsRunOfSpaces checks that a run of spaces is one segment and
// that a newline ends the run.
func TestSegmentWordsRunOfSpaces(t *testing.T) {
	got := segmentWords("a   b\n c")
	want := []string{"a", "   ", "b", "\n", " ", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("segmentWords = %q, want %q", got, want)
	}
}

// TestSegmentSentencesKeepsDecimalNumbers checks that a sentence does not end at
// the dot of a decimal number, but does end at a real full stop.
func TestSegmentSentencesKeepsDecimalNumbers(t *testing.T) {
	got := segmentSentences("Pi is 3.14. Next one!")
	if len(got) != 2 || got[0] != "Pi is 3.14. " || got[1] != "Next one!" {
		t.Fatalf("segmentSentences = %q, want the break after 3.14. only", got)
	}
}

// TestInsertGroupingShortNumbers checks that a digit string of up to three
// digits is returned as it is, and that longer ones get the separator.
func TestInsertGroupingShortNumbers(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"7", "7"},
		{"123", "123"},
		{"1234", "1,234"},
		{"1234567", "1,234,567"},
	}
	for _, tc := range tests {
		if got := insertGrouping(tc.in, ","); got != tc.want {
			t.Errorf("insertGrouping(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestCurrencyDigitsThreeDecimalCurrencies checks the ISO 4217 currencies with
// three minor units, and the default of two.
func TestCurrencyDigitsThreeDecimalCurrencies(t *testing.T) {
	for _, code := range []string{"BHD", "kwd", "TND"} {
		if got := currencyDigits(code); got != 3 {
			t.Errorf("currencyDigits(%q) = %d, want 3", code, got)
		}
	}
	for code, want := range map[string]int{"JPY": 0, "USD": 2, "": 2} {
		if got := currencyDigits(code); got != want {
			t.Errorf("currencyDigits(%q) = %d, want %d", code, got, want)
		}
	}
}

// TestEndsWithASCIILetter checks the empty string and a trailing non-letter.
func TestEndsWithASCIILetter(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"kr", true},
		{"Z", true},
		{"zł.", false},
		{"12", false},
	}
	for _, tc := range tests {
		if got := endsWithASCIILetter(tc.in); got != tc.want {
			t.Errorf("endsWithASCIILetter(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// TestLookupDateLayoutUnknownLocaleUsesEnglish checks that a locale with no
// tabled tag, after trimming its subtags, uses the English layout.
func TestLookupDateLayoutUnknownLocaleUsesEnglish(t *testing.T) {
	for index := range 2 {
		want := lookupDateLayout("en", index)
		for _, locale := range []string{"zz", "zz-ZZ", "qq_QQ-x"} {
			if got := lookupDateLayout(locale, index); got != want {
				t.Errorf("lookupDateLayout(%q, %d) = %d, want the English layout %d", locale, index, got, want)
			}
		}
	}
}
