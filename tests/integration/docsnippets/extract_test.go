//go:build !js || !wasm

package docsnippets_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// snippet represents one fenced Go code block extracted from a Markdown document.
type snippet struct {
	File       string // slash-separated path relative to repo root
	Line       int    // 1-based line number of opening fence
	CodeLine   int    // 1-based line number of first line inside the fence
	Info       string // trimmed fence info string
	Code       string // raw Go code inside the fence (LF line endings)
	SkipReason string // non-empty when explicitly marked as pseudo-code
}

func (s snippet) key() string {
	return fmt.Sprintf("%s:%d", s.File, s.Line)
}

// findRepoRoot walks upward from the current working directory until go.mod is found.
func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found above %s", dir)
		}
		dir = parent
	}
}

// discoverDocFiles returns the sorted repo-relative paths for README.md, llms.txt,
// docs/*.md, and skills/**.
func discoverDocFiles(root string) ([]string, error) {
	var files []string

	for _, name := range []string{"README.md", "llms.txt"} {
		full := filepath.Join(root, name)
		info, err := os.Stat(full)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("stat %s: %w", name, err)
		}
		if !info.IsDir() {
			files = append(files, name)
		}
	}

	docsEntries, err := os.ReadDir(filepath.Join(root, "docs"))
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read docs dir: %w", err)
	}
	for _, entry := range docsEntries {
		if entry.IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			files = append(files, filepath.ToSlash(filepath.Join("docs", entry.Name())))
		}
	}

	skillsDir := filepath.Join(root, "skills")
	if _, err := os.Stat(skillsDir); err == nil {
		err = filepath.WalkDir(skillsDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walk skills dir: %w", err)
		}
	}

	slices.Sort(files)
	return files, nil
}

// extractSnippets extracts all fenced Go code blocks from Markdown content.
func extractSnippets(relPath, content string) []snippet {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")

	var out []snippet
	var pendingSkip string
	inFence := false
	var fenceChar byte
	fenceLen := 0
	var cur snippet
	var body []string

	for i, line := range lines {
		lineNum := i + 1
		if !inFence {
			if ch, n, info, ok := parseOpeningFence(line); ok {
				inFence = true
				fenceChar = ch
				fenceLen = n
				cur = snippet{
					File:     filepath.ToSlash(relPath),
					Line:     lineNum,
					CodeLine: lineNum + 1,
					Info:     info,
				}
				if isGoFence(info) {
					if reason := skipReasonFromInfo(info); reason != "" {
						cur.SkipReason = reason
					} else if pendingSkip != "" {
						cur.SkipReason = pendingSkip
					}
				}
				body = body[:0]
				pendingSkip = ""
				continue
			}

			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if reason := skipReasonFromComment(trimmed); reason != "" {
				pendingSkip = reason
				continue
			}
			pendingSkip = ""
			continue
		}

		if isClosingFence(line, fenceChar, fenceLen) {
			if isGoFence(cur.Info) {
				cur.Code = strings.Join(body, "\n")
				out = append(out, cur)
			}
			inFence = false
			fenceChar = 0
			fenceLen = 0
			cur = snippet{}
			body = body[:0]
			continue
		}
		body = append(body, line)
	}

	return out
}

func parseOpeningFence(line string) (ch byte, length int, info string, ok bool) {
	// CommonMark allows up to 3 leading spaces before a fence marker.
	spaces := 0
	for spaces < len(line) && line[spaces] == ' ' {
		spaces++
	}
	if spaces > 3 || spaces >= len(line) {
		return 0, 0, "", false
	}
	marker := line[spaces]
	if marker != '`' && marker != '~' {
		return 0, 0, "", false
	}
	end := spaces
	for end < len(line) && line[end] == marker {
		end++
	}
	n := end - spaces
	if n < 3 {
		return 0, 0, "", false
	}
	rest := line[end:]
	// CommonMark forbids backticks in backtick fence info strings.
	if marker == '`' && strings.ContainsRune(rest, '`') {
		return 0, 0, "", false
	}
	return marker, n, strings.TrimSpace(rest), true
}

func isClosingFence(line string, ch byte, minLen int) bool {
	spaces := 0
	for spaces < len(line) && line[spaces] == ' ' {
		spaces++
	}
	if spaces > 3 || spaces >= len(line) || line[spaces] != ch {
		return false
	}
	end := spaces
	for end < len(line) && line[end] == ch {
		end++
	}
	if end-spaces < minLen {
		return false
	}
	return strings.TrimSpace(line[end:]) == ""
}

func isGoFence(info string) bool {
	if info == "" {
		return false
	}
	fields := strings.FieldsFunc(info, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == ';' || r == ':'
	})
	if len(fields) == 0 {
		return false
	}
	lang := strings.ToLower(fields[0])
	return lang == "go" || lang == "golang"
}

func skipReasonFromInfo(info string) string {
	fields := strings.FieldsFunc(strings.ToLower(info), func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == ';' || r == ':' || r == '='
	})
	for _, f := range fields[1:] {
		switch f {
		case "pseudo", "pseudocode", "pseudo-code", "no-compile", "nocompile", "not-go", "skip", "ignore":
			return "fence info marker: " + f
		}
	}
	return ""
}

func skipReasonFromComment(trimmed string) string {
	if !strings.HasPrefix(trimmed, "<!--") || !strings.HasSuffix(trimmed, "-->") {
		return ""
	}
	inner := strings.ToLower(strings.TrimSpace(trimmed[len("<!--") : len(trimmed)-len("-->")]))
	for _, marker := range []string{"pseudo-code", "pseudocode", "pseudo", "no-compile", "nocompile", "docsnippets:skip"} {
		if inner == marker || strings.HasPrefix(inner, marker+" ") || strings.HasPrefix(inner, marker+":") {
			return "html comment marker: " + marker
		}
	}
	return ""
}
