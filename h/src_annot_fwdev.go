//go:build fwdev

package h

import (
	"runtime"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// SourceAnnotationsEnabled reports whether data-fw-src source annotations are
// emitted into rendered element trees (enabled with -tags fwdev).
const SourceAnnotationsEnabled = true

// SrcLoc returns a data-fw-src="pkg/file.go:line" attribute identifying the
// direct caller site.
// (Named SrcLoc to avoid colliding with the existing HTML h.Src(url) attribute builder.)
func SrcLoc() Item {
	return srcAttrAt(1)
}

// SrcSkip returns a data-fw-src="pkg/file.go:line" attribute skipping skip
// additional caller frames beyond the direct caller.
func SrcSkip(skip int) Item {
	if skip < 0 {
		skip = 0
	}
	return srcAttrAt(1 + skip)
}

// Annotate attaches a data-fw-src="pkg/file.go:line" attribute identifying the
// caller site to node when node is a *view.ElementNode. Non-element nodes and
// nil are returned unchanged.
func Annotate(node Node) Node {
	el, ok := node.(*view.ElementNode)
	if !ok || el == nil {
		return node
	}
	attr := srcAttrAt(1)
	if attr == nil {
		return node
	}
	for i, item := range el.Items {
		if a, isAttr := item.(view.Attr); isAttr && a.Name == "data-fw-src" {
			el.Items[i] = attr
			return el
		}
	}
	el.Items = append(el.Items, attr)
	return el
}

func srcAttrAt(skip int) Item {
	_, file, line, ok := runtime.Caller(1 + skip)
	if !ok || file == "" || line <= 0 {
		return nil
	}
	return Attr("data-fw-src", formatSourceLoc(file, line))
}

func formatSourceLoc(file string, line int) string {
	norm := strings.ReplaceAll(file, "\\", "/")
	short := trimToPackageFile(norm)
	return short + ":" + strconv.Itoa(line)
}

// trimToPackageFile strips absolute directory prefixes so annotations are
// compact, deterministic, and do not leak local machine paths.
func trimToPackageFile(slashPath string) string {
	last := strings.LastIndexByte(slashPath, '/')
	if last < 0 {
		return slashPath
	}
	prev := strings.LastIndexByte(slashPath[:last], '/')
	if prev < 0 {
		return slashPath
	}
	return slashPath[prev+1:]
}
