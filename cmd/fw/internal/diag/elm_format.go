package diag

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	maxElmSourceBytes = 2 * 1024 * 1024
	elmHeaderWidth    = 78
	elmTabWidth       = 4
)

// FormatElm renders a Diagnostic in an Elm-style, colleague-friendly layout
// with a bounded source snippet (1 line of context above and below), a ^^^
// caret underline, and an optional Hint section. If rootDir is empty, the file
// is missing, unreadable, too large, or escapes rootDir, the snippet block is
// gracefully omitted while preserving the header, message, and hint.
func FormatElm(d Diagnostic, rootDir string) string {
	var b strings.Builder

	severity := strings.ToUpper(strings.TrimSpace(d.Severity))
	if severity == "" {
		severity = "ERROR"
	}
	code := strings.TrimSpace(d.Code)
	if code == "" {
		code = "FW-DIAG"
	}

	loc := formatElmLocation(d)
	prefix := fmt.Sprintf("-- %s: %s ", severity, code)
	if loc != "" {
		dashCount := elmHeaderWidth - len(prefix) - len(loc) - 1
		if dashCount < 4 {
			dashCount = 4
		}
		b.WriteString(prefix)
		b.WriteString(strings.Repeat("-", dashCount))
		b.WriteByte(' ')
		b.WriteString(loc)
	} else {
		dashCount := elmHeaderWidth - len(prefix)
		if dashCount < 4 {
			dashCount = 4
		}
		b.WriteString(prefix)
		b.WriteString(strings.Repeat("-", dashCount))
	}

	msg := strings.TrimSpace(d.Message)
	if msg != "" {
		b.WriteString("\n\n")
		b.WriteString(msg)
	}

	if snippet := renderElmSnippet(d, rootDir); snippet != "" {
		b.WriteString("\n\n")
		b.WriteString(snippet)
	}

	hint := strings.TrimSpace(d.Hint)
	if hint != "" {
		b.WriteString("\n\nHint:\n")
		for i, line := range strings.Split(hint, "\n") {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("  ")
			b.WriteString(strings.TrimRight(line, "\r"))
		}
	}

	return b.String()
}

// FormatElmReport renders multiple Diagnostics using FormatElm, separated by
// blank lines. It returns an empty string when diags is empty.
func FormatElmReport(diags []Diagnostic, rootDir string) string {
	if len(diags) == 0 {
		return ""
	}
	parts := make([]string, 0, len(diags))
	for _, d := range diags {
		parts = append(parts, FormatElm(d, rootDir))
	}
	return strings.Join(parts, "\n\n")
}

func formatElmLocation(d Diagnostic) string {
	file := filepath.ToSlash(strings.TrimSpace(d.File))
	if file == "" {
		return ""
	}
	if d.Line <= 0 {
		return file
	}
	if d.Col <= 0 {
		return fmt.Sprintf("%s:%d", file, d.Line)
	}
	return fmt.Sprintf("%s:%d:%d", file, d.Line, d.Col)
}

func renderElmSnippet(d Diagnostic, rootDir string) string {
	if d.File == "" || d.Line <= 0 || rootDir == "" {
		return ""
	}
	lines, ok := readBoundedSourceLines(rootDir, d.File)
	if !ok || d.Line > len(lines) {
		return ""
	}

	startLine := d.Line - 1
	if startLine < 1 {
		startLine = 1
	}
	endLine := d.Line + 1
	if endLine > len(lines) {
		endLine = len(lines)
	}

	numWidth := len(strconv.Itoa(endLine))
	var b strings.Builder
	for lineNo := startLine; lineNo <= endLine; lineNo++ {
		if lineNo > startLine {
			b.WriteByte('\n')
		}
		rawLine := strings.TrimRight(lines[lineNo-1], "\r")
		displayLine := expandTabs(rawLine, elmTabWidth)
		fmt.Fprintf(&b, "  %*d | %s", numWidth, lineNo, displayLine)
		if lineNo == d.Line {
			caretPrefix, carets := buildElmCaret(rawLine, displayLine, d.Col)
			fmt.Fprintf(&b, "\n  %*s | %s%s", numWidth, "", caretPrefix, carets)
		}
	}
	return b.String()
}

func readBoundedSourceLines(rootDir, file string) ([]string, bool) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, false
	}
	absRoot = filepath.Clean(absRoot)

	target := file
	if !filepath.IsAbs(target) {
		target = filepath.Join(absRoot, target)
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return nil, false
	}
	absTarget = filepath.Clean(absTarget)

	if !isWithinRoot(absRoot, absTarget) {
		return nil, false
	}

	// Verify resolved symlinks cannot escape rootDir.
	if realRoot, err1 := filepath.EvalSymlinks(absRoot); err1 == nil {
		realTarget, err2 := filepath.EvalSymlinks(absTarget)
		if err2 != nil {
			return nil, false
		}
		if !isWithinRoot(realRoot, realTarget) {
			return nil, false
		}
		absTarget = realTarget
	}

	info, err := os.Stat(absTarget)
	if err != nil || info.IsDir() || info.Size() > maxElmSourceBytes {
		return nil, false
	}

	f, err := os.Open(absTarget)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxElmSourceBytes+1))
	if err != nil || len(data) > maxElmSourceBytes {
		return nil, false
	}

	return strings.Split(string(data), "\n"), true
}

func isWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func expandTabs(s string, tabWidth int) string {
	if !strings.ContainsRune(s, '\t') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	col := 0
	for _, r := range s {
		if r == '\t' {
			spaces := tabWidth - (col % tabWidth)
			b.WriteString(strings.Repeat(" ", spaces))
			col += spaces
		} else {
			b.WriteRune(r)
			col++
		}
	}
	return b.String()
}

func displayColFromByteCol(rawLine string, col int, tabWidth int) int {
	if col <= 1 {
		return 0
	}
	limit := col - 1
	if limit > len(rawLine) {
		limit = len(rawLine)
	}
	disp := 0
	// Range over the whole string and stop at rune start offsets: slicing at a
	// byte limit can split a multi-byte rune, which would count its bytes twice.
	for i, r := range rawLine {
		if i >= limit {
			break
		}
		if r == '\t' {
			disp += tabWidth - (disp % tabWidth)
		} else {
			disp++
		}
	}
	return disp
}

func buildElmCaret(rawLine, displayLine string, col int) (string, string) {
	trimmedRight := strings.TrimRight(displayLine, " ")
	lineLen := len([]rune(trimmedRight))
	leadingSpaces := lineLen - len([]rune(strings.TrimLeft(trimmedRight, " ")))

	if lineLen == 0 {
		return "", "^"
	}

	start := leadingSpaces
	if col > 0 {
		start = displayColFromByteCol(rawLine, col, elmTabWidth)
		if start > lineLen {
			start = lineLen
		}
	}
	length := lineLen - start
	if length < 1 {
		length = 1
	}
	return strings.Repeat(" ", start), strings.Repeat("^", length)
}
