package h

import (
	"strconv"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

func helperCallSrcLoc() Item {
	return SrcLoc()
}

func helperCallSrcSkip(skip int) Item {
	return SrcSkip(skip)
}

func findDataFWSrc(el *view.ElementNode) (string, bool) {
	for _, it := range el.Items {
		if a, ok := it.(view.Attr); ok && a.Name == "data-fw-src" {
			return a.Value, true
		}
	}
	return "", false
}

func TestSourceAnnotations(t *testing.T) {
	srcItem := SrcLoc()
	skipItem := helperCallSrcSkip(1)
	directSkipItem := SrcSkip(0)
	el := Div(T("hello"))
	annotated := Annotate(el)

	if !SourceAnnotationsEnabled {
		if srcItem != nil {
			t.Fatalf("SrcLoc() in !fwdev = %#v, want nil", srcItem)
		}
		if skipItem != nil {
			t.Fatalf("SrcSkip(1) in !fwdev = %#v, want nil", skipItem)
		}
		if directSkipItem != nil {
			t.Fatalf("SrcSkip(0) in !fwdev = %#v, want nil", directSkipItem)
		}
		if annotated != el {
			t.Fatalf("Annotate(el) in !fwdev changed node pointer")
		}
		if got, ok := findDataFWSrc(el.(*view.ElementNode)); ok {
			t.Fatalf("expected no data-fw-src in !fwdev, got %q", got)
		}
		return
	}

	// -tags fwdev assertions:
	a, ok := srcItem.(view.Attr)
	if !ok || a.Name != "data-fw-src" || !a.Set {
		t.Fatalf("SrcLoc() in fwdev = %#v, want data-fw-src view.Attr", srcItem)
	}
	if !strings.HasPrefix(a.Value, "h/src_annot_test.go:") {
		t.Fatalf("SrcLoc() value = %q, want prefix h/src_annot_test.go:", a.Value)
	}
	srcLine := parseLineSuffix(t, a.Value)

	// SrcSkip(1) inside helperCallSrcSkip points to this test function (after SrcLoc()).
	sa, ok := skipItem.(view.Attr)
	if !ok || sa.Name != "data-fw-src" {
		t.Fatalf("SrcSkip(1) in fwdev = %#v, want data-fw-src view.Attr", skipItem)
	}
	if !strings.HasPrefix(sa.Value, "h/src_annot_test.go:") {
		t.Fatalf("SrcSkip(1) value = %q, want prefix h/src_annot_test.go:", sa.Value)
	}
	if parseLineSuffix(t, sa.Value) != srcLine+1 {
		t.Fatalf("SrcSkip(1) line = %d, want %d", parseLineSuffix(t, sa.Value), srcLine+1)
	}

	// SrcSkip(0) points to the direct caller line.
	dsa, ok := directSkipItem.(view.Attr)
	if !ok || parseLineSuffix(t, dsa.Value) != srcLine+2 {
		t.Fatalf("SrcSkip(0) = %#v, want line %d", directSkipItem, srcLine+2)
	}

	// Negative skip clamps to 0.
	neg := SrcSkip(-3)
	if na, ok := neg.(view.Attr); !ok || !strings.HasPrefix(na.Value, "h/src_annot_test.go:") {
		t.Fatalf("SrcSkip(-3) = %#v, want caller h/src_annot_test.go:*", neg)
	}

	// Helper call points to helperCallSrcLoc, not this test function.
	ha, ok := helperCallSrcLoc().(view.Attr)
	if !ok || !strings.HasPrefix(ha.Value, "h/src_annot_test.go:") {
		t.Fatalf("helperCallSrcLoc() = %#v", ha)
	}
	if parseLineSuffix(t, ha.Value) != 12 {
		t.Fatalf("helperCallSrcLoc() line = %d, want 12", parseLineSuffix(t, ha.Value))
	}

	// Annotate attaches data-fw-src to *view.ElementNode.
	elNode, ok := annotated.(*view.ElementNode)
	if !ok {
		t.Fatalf("Annotate(el) returned %T, want *view.ElementNode", annotated)
	}
	got, ok := findDataFWSrc(elNode)
	if !ok || parseLineSuffix(t, got) != srcLine+4 {
		t.Fatalf("Annotate(el) data-fw-src = (%q, %v), want line %d", got, ok, srcLine+4)
	}

	// Re-annotating updates data-fw-src in place without duplicating attributes.
	reAnnotated := Annotate(elNode).(*view.ElementNode)
	count := 0
	for _, it := range reAnnotated.Items {
		if attr, ok := it.(view.Attr); ok && attr.Name == "data-fw-src" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("re-Annotate created %d data-fw-src attributes, want 1", count)
	}

	// Annotate leaves non-element nodes and nil unchanged.
	txt := T("plain")
	if got := Annotate(txt); got != txt {
		t.Fatalf("Annotate(T) altered node")
	}
	if got := Annotate(nil); got != nil {
		t.Fatalf("Annotate(nil) = %#v, want nil", got)
	}
}

func parseLineSuffix(t *testing.T, loc string) int {
	t.Helper()
	idx := strings.LastIndexByte(loc, ':')
	if idx < 0 {
		t.Fatalf("loc %q missing line separator", loc)
	}
	n, err := strconv.Atoi(loc[idx+1:])
	if err != nil {
		t.Fatalf("loc %q invalid line number: %v", loc, err)
	}
	return n
}
