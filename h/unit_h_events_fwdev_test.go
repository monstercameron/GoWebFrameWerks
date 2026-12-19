//go:build fwdev

package h

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func TestUnitSourceAnnotFormatAndTrim(t *testing.T) {
	cases := []struct {
		name     string
		file     string
		line     int
		wantTrim string
		wantLoc  string
	}{
		{"windows backslash path", `C:\Users\dev\repo\pkg\file.go`, 42, "pkg/file.go", "pkg/file.go:42"},
		{"posix absolute path", "/home/dev/repo/h/view.go", 10, "h/view.go", "h/view.go:10"},
		{"single segment", "main.go", 1, "main.go", "main.go:1"},
		{"two segments", "h/events.go", 99, "h/events.go", "h/events.go:99"},
		{"trailing slash", "a/b/", 5, "b/", "b/:5"},
		{"empty path", "", 0, "", ":0"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatSourceLoc(tc.file, tc.line); got != tc.wantLoc {
				t.Errorf("formatSourceLoc(%q, %d) = got %q, want %q", tc.file, tc.line, got, tc.wantLoc)
			}
		})
	}

	if got := SrcSkip(9999); got != nil {
		t.Errorf("SrcSkip(9999) = got %#v, want nil", got)
	}

	frag := Fragment(T("a"), T("b"))
	if got := Annotate(frag); got != frag {
		t.Errorf("Annotate(Fragment) altered node: got %#v, want %#v", got, frag)
	}

	none := None()
	if got := Annotate(none); got != none {
		t.Errorf("Annotate(None) altered node: got %#v, want %#v", got, none)
	}

	el := Div(Attr("data-fw-src", "old/file.go:1"))
	annotated := Annotate(el).(*view.ElementNode)
	count := 0
	for _, it := range annotated.Items {
		if a, ok := it.(view.Attr); ok && a.Name == "data-fw-src" {
			count++
			if a.Value == "old/file.go:1" {
				t.Errorf("Annotate did not replace existing data-fw-src attribute")
			}
		}
	}
	if count != 1 {
		t.Errorf("Annotate data-fw-src count = got %d, want 1", count)
	}
}
