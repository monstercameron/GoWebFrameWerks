package fwerr

import (
	"strconv"
	"strings"
)

const elmRuleWidth = 76

// Explain formats err as a friendly, Elm-style multi-line diagnostic using
// the framework and custom application error-code catalog. It returns "" for
// nil errors and handles non-FW errors gracefully.
//
// Zero fmt and zero reflect are imported so it stays Wasm-pure.
func Explain(err error) string {
	return formatExplain(err, "", 0, "", false)
}

// ExplainSnippet formats err as an Elm-style diagnostic including a source
// code gutter pointing at the offending line with a ^^^ caret underline. It
// returns "" for nil errors.
func ExplainSnippet(err error, file string, line int, sourceLine string) string {
	return formatExplain(err, file, line, sourceLine, true)
}

func formatExplain(err error, file string, line int, sourceLine string, withSnippet bool) string {
	if err == nil {
		return ""
	}

	code := CodeOf(err)
	rawMsg := err.Error()

	var b strings.Builder
	b.Grow(len(rawMsg) + len(sourceLine) + 192)

	if code == "" {
		b.WriteString(elmHeader("ERROR"))
		b.WriteString("\n\n")
		b.WriteString(rawMsg)
		if withSnippet {
			writeSnippetBlock(&b, file, line, sourceLine)
		}
		return b.String()
	}

	entry, ok := Lookup(code)
	if !ok {
		b.WriteString(elmHeader(code + " (unregistered)"))
		b.WriteString("\n\n")
		b.WriteString(stripCodePrefix(rawMsg, code))
		if withSnippet {
			writeSnippetBlock(&b, file, line, sourceLine)
		}
		return b.String()
	}

	severity := "fatal"
	if entry.Recoverable {
		severity = "recoverable"
	}
	b.WriteString(elmHeader(code + " (" + entry.Family + ", " + severity + ")"))
	b.WriteString("\n\n")
	b.WriteString(entry.Headline)

	if withSnippet {
		writeSnippetBlock(&b, file, line, sourceLine)
	}

	detail := stripCodePrefix(rawMsg, code)
	if detail != "" {
		b.WriteString("\n\nDetails:\n")
		writeIndented(&b, detail, "  ")
	}

	if entry.Fix != "" {
		b.WriteString("\n\nHow to fix:\n")
		writeIndented(&b, entry.Fix, "  ")
	}

	return b.String()
}

func elmHeader(label string) string {
	prefix := "-- " + label + " "
	pad := elmRuleWidth - len(prefix)
	if pad < 3 {
		pad = 3
	}
	return prefix + strings.Repeat("-", pad)
}

func stripCodePrefix(msg, code string) string {
	tag := "[" + code + "] "
	if strings.HasPrefix(msg, tag) {
		return msg[len(tag):]
	}
	if msg == "["+code+"]" {
		return ""
	}
	return msg
}

func writeIndented(b *strings.Builder, text, indent string) {
	lines := strings.Split(text, "\n")
	for i, ln := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(indent)
		b.WriteString(ln)
	}
}

func writeSnippetBlock(b *strings.Builder, file string, line int, sourceLine string) {
	if file == "" && sourceLine == "" && line <= 0 {
		return
	}
	b.WriteString("\n\n")

	lineStr := ""
	if line > 0 {
		lineStr = strconv.Itoa(line)
	}

	if file != "" {
		b.WriteString(file)
		if lineStr != "" {
			b.WriteByte(':')
			b.WriteString(lineStr)
		}
		b.WriteByte('\n')
	}

	gutterWidth := len(lineStr)
	if gutterWidth < 1 {
		gutterWidth = 1
	}
	blankGutter := strings.Repeat(" ", gutterWidth) + " |"

	b.WriteString(blankGutter)
	b.WriteByte('\n')

	if lineStr != "" {
		b.WriteString(lineStr)
	} else {
		b.WriteByte(' ')
	}
	b.WriteString(" | ")
	b.WriteString(sourceLine)
	b.WriteByte('\n')

	b.WriteString(blankGutter)
	b.WriteByte(' ')

	leadLen := 0
	for leadLen < len(sourceLine) && (sourceLine[leadLen] == ' ' || sourceLine[leadLen] == '\t') {
		b.WriteByte(sourceLine[leadLen])
		leadLen++
	}
	trimmed := strings.TrimRight(sourceLine[leadLen:], " \t\r\n")
	caretLen := len(trimmed)
	if caretLen == 0 {
		caretLen = 3
	}
	b.WriteString(strings.Repeat("^", caretLen))
}
