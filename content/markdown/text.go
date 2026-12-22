//go:build !js || !wasm

package markdown

import (
	"math"
	"strings"
	"unicode/utf8"
)

// plainTokens returns the visible text of inline tokens, without tags. Link
// destinations and image sources are not included.
func plainTokens(toks []tok) string {
	var b strings.Builder
	for i := range toks {
		t := &toks[i]
		switch t.kind {
		case tText, tCode, tAutolink:
			b.WriteString(t.text)
		case tDelim:
			b.WriteString(strings.Repeat(string(t.ch), t.count))
		case tSoft, tHard:
			b.WriteByte(' ')
		}
	}
	return b.String()
}

func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// addPlain appends the plain text of toks to the document text used for the
// excerpt and word count.
func (r *renderer) addPlain(toks []tok) {
	r.plain.WriteString(plainTokens(toks))
	r.plain.WriteByte(' ')
}

func (r *renderer) meta() Meta {
	text := normalizeSpace(r.plain.String())
	words := 0
	if text != "" {
		words = strings.Count(text, " ") + 1
	}
	minutes := 0
	if words > 0 {
		minutes = int(math.Ceil(float64(words) / float64(r.cfg.wordsPerMinute)))
		minutes = max(minutes, 1)
	}
	return Meta{
		TOC:            r.toc,
		Excerpt:        truncateRunes(text, r.cfg.excerptRunes),
		WordCount:      words,
		ReadingMinutes: minutes,
	}
}

// truncateRunes returns s when it has at most n runes. Otherwise it cuts at the
// last space that fits and appends "...", keeping the result within n runes.
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	limit := n - 3
	cut := s
	count := 0
	for i := range s {
		if count == limit {
			cut = s[:i]
			break
		}
		count++
	}
	if sp := strings.LastIndexByte(cut, ' '); sp > 0 {
		cut = cut[:sp]
	}
	return strings.TrimRight(cut, " ") + "..."
}
