package tools

import "testing"

func TestBugfixIssue15XLIFFRejectsInvalidLocale(t *testing.T) {
	cases := []struct {
		name   string
		locale string
	}{
		{name: "nul", locale: "en\x00US"},
		{name: "invalid utf8", locale: "en\xffUS"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := renderXLIFF12(tc.locale, nil)
			if err == nil {
				t.Fatal("renderXLIFF12 returned nil error, want error")
			}
		})
	}
}

// TestBugfixIssue15XLIFFRejectsBadEntries covers #15 item 3: duplicate keys
// produce colliding trans-unit ids, and control characters were silently
// rewritten to U+FFFD by encoding/xml. Both must be rejected.
func TestBugfixIssue15XLIFFRejectsBadEntries(t *testing.T) {
	cases := []struct {
		name    string
		entries []ExtractedMessage
		wantErr bool
	}{
		{name: "clean entry", entries: []ExtractedMessage{{Key: "greet.hello", Kinds: []string{"t"}}}, wantErr: false},
		{name: "duplicate key", entries: []ExtractedMessage{
			{Key: "dup", Kinds: []string{"t"}},
			{Key: "dup", Kinds: []string{"plural"}},
		}, wantErr: true},
		{name: "nul in key", entries: []ExtractedMessage{{Key: "bad\x00key", Kinds: []string{"t"}}}, wantErr: true},
		{name: "escape control in key", entries: []ExtractedMessage{{Key: "bad\x1bkey", Kinds: []string{"t"}}}, wantErr: true},
		{name: "invalid utf8 in key", entries: []ExtractedMessage{{Key: "bad\xffkey", Kinds: []string{"t"}}}, wantErr: true},
		{name: "control char in location", entries: []ExtractedMessage{{Key: "ok", Kinds: []string{"t"}, Locations: []string{"a\x01.go:1"}}}, wantErr: true},
		{name: "tab in key is allowed", entries: []ExtractedMessage{{Key: "a\tb", Kinds: []string{"t"}}}, wantErr: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := renderXLIFF12("en", tc.entries)
			if (err != nil) != tc.wantErr {
				t.Fatalf("renderXLIFF12 err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
