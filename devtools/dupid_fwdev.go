//go:build fwdev

package devtools

import (
	"strconv"
	"strings"
)

// DuplicateIDWarner reports each DOM id that occurs more than once, once per warner. It is
// dev-only: it compiles to nothing without -tags fwdev. Its state lives in the value, not in
// a package variable, so each dev session or test keeps its own record.
type DuplicateIDWarner struct {
	reported map[string]bool
}

// NewDuplicateIDWarner returns a warner that has reported nothing yet.
func NewDuplicateIDWarner() *DuplicateIDWarner {
	return &DuplicateIDWarner{reported: make(map[string]bool)}
}

// Check takes the ids found in a DOM scan, in document order, and returns the ids that occur
// more than once and that this warner has not reported before, in first-seen order. Call it
// after mount and after each commit that adds ids. An id that is already reported is not
// returned again, so the warning is deduplicated.
func (w *DuplicateIDWarner) Check(ids []string) []string {
	if w == nil {
		return nil
	}
	if w.reported == nil {
		w.reported = make(map[string]bool)
	}
	count := make(map[string]int, len(ids))
	var order []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		if count[id] == 0 {
			order = append(order, id)
		}
		count[id]++
	}
	var dups []string
	for _, id := range order {
		if count[id] > 1 && !w.reported[id] {
			w.reported[id] = true
			dups = append(dups, id)
		}
	}
	return dups
}

// duplicateIDMessage formats the console warning for id, given the tag name of each element
// that carries it, for example `on <div>, <span>`. The id is quoted so whitespace or quotes in
// it stay visible.
func duplicateIDMessage(id string, tags []string) string {
	named := make([]string, len(tags))
	for i, tag := range tags {
		named[i] = "<" + strings.ToLower(tag) + ">"
	}
	return "[GoWebFrameWerks] duplicate DOM id " + strconv.Quote(id) + " on " + strings.Join(named, ", ")
}
