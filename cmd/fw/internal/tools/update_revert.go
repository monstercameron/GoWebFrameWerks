package tools

import (
	"go/token"
	"strings"
)

// maxRevertHunks bounds the work of the per-hunk revert: each hunk costs one
// type check of the file's package, so a file with more hunks is reverted whole.
const maxRevertHunks = 24

// maxDiffCells bounds the line diff table (old lines times new lines).
const maxDiffCells = 4_000_000

// lineHunk is one contiguous change between the original and the rewritten
// source: lines [aStart, aEnd) of the original became [bStart, bEnd).
type lineHunk struct {
	aStart, aEnd int
	bStart, bEnd int
}

// diffHunks returns the changed hunks between the line slices a and b, or nil
// when they are equal or too large to diff.
//
// Rewrites are made by mutating the AST and printing the file once, so the
// individual edits are not independent patches. A line diff recovers the
// independent patches from the two texts, and fw update can then keep every
// patch that type-checks. Edits on neighboring lines land in one hunk and are
// kept or dropped together.
func diffHunks(a, b []string) []lineHunk {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	am, bm := a[pre:len(a)-suf], b[pre:len(b)-suf]
	if len(am) == 0 && len(bm) == 0 {
		return nil
	}
	if (len(am)+1)*(len(bm)+1) > maxDiffCells {
		return nil
	}
	w := len(bm) + 1
	lcs := make([]int32, (len(am)+1)*w)
	for i := len(am) - 1; i >= 0; i-- {
		for j := len(bm) - 1; j >= 0; j-- {
			if am[i] == bm[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else {
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	var out []lineHunk
	var cur *lineHunk
	flush := func() {
		if cur != nil {
			out = append(out, *cur)
			cur = nil
		}
	}
	i, j := 0, 0
	for i < len(am) || j < len(bm) {
		if i < len(am) && j < len(bm) && am[i] == bm[j] {
			flush()
			i++
			j++
			continue
		}
		if cur == nil {
			cur = &lineHunk{aStart: pre + i, aEnd: pre + i, bStart: pre + j, bEnd: pre + j}
		}
		switch {
		case j >= len(bm) || (i < len(am) && lcs[(i+1)*w+j] >= lcs[i*w+j+1]):
			i++
			cur.aEnd = pre + i
		default:
			j++
			cur.bEnd = pre + j
		}
	}
	flush()
	return out
}

// applyHunks builds the source that keeps the rewritten text of the hunks with
// keep[i] set and the original text of every other hunk.
func applyHunks(a, b []string, hunks []lineHunk, keep []bool) string {
	out := make([]string, 0, len(b))
	pos := 0
	for i, h := range hunks {
		out = append(out, a[pos:h.aStart]...)
		if keep[i] {
			out = append(out, b[h.bStart:h.bEnd]...)
		} else {
			out = append(out, a[h.aStart:h.aEnd]...)
		}
		pos = h.aEnd
	}
	out = append(out, a[pos:]...)
	return strings.Join(out, "\n")
}

// keepSafeHunks tries to keep the part of the rewrite of srcs[idx] that does
// not raise the file's type error count. It drops a hunk when removing it
// strictly lowers the count of the file, and keeps it otherwise, so an edit
// that swaps one error for another stays and an edit that adds one goes, even
// when the file's total stays level because another edit fixed an error. It
// returns true, with
// the source updated and a FW-UPDATE-TYPECHECK hint per dropped hunk, when the
// result has no more errors than the original (before); it returns false and
// leaves the source untouched when no subset achieves that, and the caller
// reverts the whole file.
func keepSafeHunks(srcs, candidates []*updateSource, idx int, after updateCheck, beforeCount int, tags []string) bool {
	s := srcs[idx]
	orig := strings.Split(string(s.src), "\n")
	rewritten := strings.Split(string(s.out), "\n")
	hunks := diffHunks(orig, rewritten)
	if len(hunks) == 0 || len(hunks) > maxRevertHunks {
		return updateErrorCount(after.errors[s.rel]) <= beforeCount
	}
	keep := make([]bool, len(hunks))
	for i := range keep {
		keep[i] = true
	}
	errs := after.errors[s.rel]
	count := updateErrorCount(errs)
	type dropped struct {
		h    lineHunk
		msgs []string
	}
	var drops []dropped
	for i := range hunks {
		keep[i] = false
		trialErrs, ok := trialHunkErrors(srcs, candidates, idx, applyHunks(orig, rewritten, hunks, keep), tags)
		trialCount := updateErrorCount(trialErrs)
		if !ok || trialCount >= count {
			keep[i] = true
			continue
		}
		drops = append(drops, dropped{h: hunks[i], msgs: introducedMessages(trialErrs, errs)})
		errs, count = trialErrs, trialCount
	}
	if count > beforeCount {
		return false
	}
	nKept := 0
	for _, k := range keep {
		if k {
			nKept++
		}
	}
	if nKept == 0 {
		return false
	}
	s.out = []byte(applyHunks(orig, rewritten, hunks, keep))
	for _, d := range drops {
		// An edit belongs to the hunk when its original line falls in it.
		var lost, kept []UpdateEdit
		for _, e := range s.edits {
			if e.Line > d.h.aStart && e.Line <= max(d.h.aEnd, d.h.aStart+1) {
				lost = append(lost, e)
			} else {
				kept = append(kept, e)
			}
		}
		s.edits = kept
		if len(lost) == 0 {
			lost = []UpdateEdit{{Line: d.h.aStart + 1}}
		}
		s.hints = append(s.hints, revertHints(s.rel, lost, d.msgs)...)
	}
	return true
}

// trialHunkErrors type-checks the package of srcs[idx] with its source
// replaced by content, and returns the file's errors. ok is false when content
// does not parse or the file's imports did not load.
func trialHunkErrors(srcs, candidates []*updateSource, idx int, content string, tags []string) (map[string]int, bool) {
	s := srcs[idx]
	fset := token.NewFileSet()
	var trial []*updateSource
	for i, c := range candidates {
		if c.dir != s.dir {
			continue
		}
		t := &updateSource{abs: c.abs, rel: c.rel, dir: c.dir, skip: c.skip, src: c.src}
		if i == idx {
			t.src = []byte(content)
		}
		if err := parseUpdateSource(fset, t, t.src); err != nil {
			if i == idx {
				return nil, false
			}
			t.f = nil
		}
		trial = append(trial, t)
	}
	res := checkUpdateSources(fset, trial, tags)
	if hasImportFailure(res.errors[s.rel]) {
		return nil, false
	}
	return res.errors[s.rel], true
}
