//go:build fwdev

package devtools

import (
	"slices"
	"testing"
)

// TestDuplicateIDWarnerReportsOncePerDuplicate checks #51: each duplicate DOM id is returned once,
// in first-seen order, and a later scan that repeats it is silent.
func TestDuplicateIDWarnerReportsOncePerDuplicate(t *testing.T) {
	tests := []struct {
		name  string
		scans [][]string
		want  [][]string
	}{
		{
			name:  "no duplicates reports nothing",
			scans: [][]string{{"a", "b", "c"}},
			want:  [][]string{nil},
		},
		{
			name:  "duplicate is reported once across scans",
			scans: [][]string{{"x", "y", "x"}, {"x", "y", "x", "z", "z"}},
			want:  [][]string{{"x"}, {"z"}},
		},
		{
			name:  "empty ids are ignored",
			scans: [][]string{{"", "", "q"}},
			want:  [][]string{nil},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := NewDuplicateIDWarner()
			for i, ids := range tc.scans {
				got := w.Check(ids)
				if !slices.Equal(got, tc.want[i]) {
					t.Fatalf("scan %d: Check = %v, want %v", i, got, tc.want[i])
				}
			}
		})
	}
}

// TestDuplicateIDMessageNamesElements checks that the warning quotes the id and names each
// conflicting element tag, so the developer can find both sides of the collision.
func TestDuplicateIDMessageNamesElements(t *testing.T) {
	tests := []struct {
		name string
		id   string
		tags []string
		want string
	}{
		{
			name: "two siblings",
			id:   "email",
			tags: []string{"INPUT", "INPUT"},
			want: `[GoWebFrameWerks] duplicate DOM id "email" on <input>, <input>`,
		},
		{
			name: "id with quotes is escaped",
			id:   `a"b`,
			tags: []string{"DIV"},
			want: `[GoWebFrameWerks] duplicate DOM id "a\"b" on <div>`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := duplicateIDMessage(tc.id, tc.tags); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
