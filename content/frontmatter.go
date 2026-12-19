// Package content provides a zero-dependency typed content layer with a
// YAML-subset frontmatter parser, build-time validated fs.FS collections, and
// owner-scoped reactive live collections.
package content

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
)

func frontmatterErr(line int, msg string) error {
	return errcode.New(errcode.ContentFrontmatter, "content: frontmatter line "+strconv.Itoa(line)+": "+msg, nil)
}

// ParseFrontmatter extracts and parses a YAML-subset frontmatter block delimited
// by leading "---" and closing "---" lines.
//
// Supported value types are string (plain, single-quoted, or double-quoted),
// int, float64, bool, []string (inline [a, b] or bullet "- item" lists), and
// time.Time (YYYY-MM-DD or RFC3339/RFC3339Nano).
//
// If raw does not begin with a "---" delimiter line, an empty map and the
// unmodified raw string are returned with a nil error.
func ParseFrontmatter(raw string) (map[string]any, string, error) {
	input := strings.TrimPrefix(raw, "\xef\xbb\xbf")
	if !strings.HasPrefix(input, "---") {
		return map[string]any{}, raw, nil
	}

	norm := strings.ReplaceAll(input, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return map[string]any{}, raw, nil
	}

	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		return nil, "", frontmatterErr(1, "unterminated frontmatter block (missing closing ---)")
	}

	fields := make(map[string]any)
	var listKey string

	for i := 1; i < closeIdx; i++ {
		lineNum := i + 1
		rawLine := lines[i]
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		// Bullet list item for the active listKey.
		if trimmed == "-" || strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "-\t") {
			if listKey == "" {
				return nil, "", frontmatterErr(lineNum, "unexpected list item without a preceding key")
			}
			itemRaw := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
			val, err := parseListItem(itemRaw, lineNum)
			if err != nil {
				return nil, "", err
			}
			cur, _ := fields[listKey].([]string)
			fields[listKey] = append(cur, val)
			continue
		}

		colonIdx := strings.IndexByte(rawLine, ':')
		if colonIdx < 0 {
			return nil, "", frontmatterErr(lineNum, "expected key: value pair")
		}
		key := strings.TrimSpace(rawLine[:colonIdx])
		if key == "" {
			return nil, "", frontmatterErr(lineNum, "empty key")
		}
		rest := strings.TrimSpace(rawLine[colonIdx+1:])
		if rest == "" || strings.HasPrefix(rest, "#") {
			// Start of a potential bullet list; initialized as empty []string.
			listKey = key
			fields[key] = []string{}
			continue
		}

		listKey = ""
		val, err := parseScalarOrInlineList(rest, lineNum)
		if err != nil {
			return nil, "", err
		}
		fields[key] = val
	}

	var body string
	if closeIdx+1 < len(lines) {
		body = strings.Join(lines[closeIdx+1:], "\n")
	}
	return fields, body, nil
}

func parseListItem(raw string, lineNum int) (string, error) {
	if raw == "" {
		return "", frontmatterErr(lineNum, "empty list item")
	}
	if raw[0] == '"' || raw[0] == '\'' {
		var (
			s, rest string
			err     error
		)
		if raw[0] == '"' {
			s, rest, err = parseDoubleQuoted(raw, lineNum)
		} else {
			s, rest, err = parseSingleQuoted(raw, lineNum)
		}
		if err != nil {
			return "", err
		}
		// Text after the closing quote is an error unless it is a comment, so
		// "a" junk is rejected instead of silently read as "a".
		if trimmed := strings.TrimSpace(rest); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			return "", frontmatterErr(lineNum, "unexpected trailing content after quoted list item")
		}
		return s, nil
	}
	return stripInlineComment(raw), nil
}

func parseScalarOrInlineList(raw string, lineNum int) (any, error) {
	if raw[0] == '[' {
		return parseInlineStringList(raw, lineNum)
	}
	if raw[0] == '"' {
		s, rest, err := parseDoubleQuoted(raw, lineNum)
		if err != nil {
			return nil, err
		}
		rest = strings.TrimSpace(rest)
		if rest != "" && !strings.HasPrefix(rest, "#") {
			return nil, frontmatterErr(lineNum, "unexpected trailing content after quoted string")
		}
		return s, nil
	}
	if raw[0] == '\'' {
		s, rest, err := parseSingleQuoted(raw, lineNum)
		if err != nil {
			return nil, err
		}
		rest = strings.TrimSpace(rest)
		if rest != "" && !strings.HasPrefix(rest, "#") {
			return nil, frontmatterErr(lineNum, "unexpected trailing content after quoted string")
		}
		return s, nil
	}

	clean := stripInlineComment(raw)
	if clean == "true" {
		return true, nil
	}
	if clean == "false" {
		return false, nil
	}
	if t, ok := parseFrontmatterTime(clean); ok {
		return t, nil
	}
	if n, err := strconv.Atoi(clean); err == nil {
		return n, nil
	}
	// ParseFloat also accepts "NaN", "Inf" and "infinity"; the frontmatter
	// subset only knows finite numbers, so those stay plain strings.
	if f, err := strconv.ParseFloat(clean, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f, nil
	}
	return clean, nil
}

func parseFrontmatterTime(s string) (time.Time, bool) {
	if len(s) == 10 && s[4] == '-' && s[7] == '-' {
		if t, err := time.Parse("2006-01-02", s); err == nil {
			return t, true
		}
		return time.Time{}, false
	}
	if len(s) >= 20 && s[4] == '-' && s[7] == '-' && (s[10] == 'T' || s[10] == 't') {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func parseInlineStringList(raw string, lineNum int) ([]string, error) {
	inner := raw[1:]
	out := []string{}
	i := 0
	n := len(inner)
	for {
		for i < n && (inner[i] == ' ' || inner[i] == '\t') {
			i++
		}
		if i >= n {
			return nil, frontmatterErr(lineNum, "unterminated inline list (missing ])")
		}
		if inner[i] == ']' {
			rest := strings.TrimSpace(inner[i+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return nil, frontmatterErr(lineNum, "unexpected trailing content after inline list")
			}
			return out, nil
		}

		var item string
		switch inner[i] {
		case '"':
			s, rem, err := parseDoubleQuoted(inner[i:], lineNum)
			if err != nil {
				return nil, err
			}
			item = s
			i = n - len(rem)
		case '\'':
			s, rem, err := parseSingleQuoted(inner[i:], lineNum)
			if err != nil {
				return nil, err
			}
			item = s
			i = n - len(rem)
		default:
			start := i
			for i < n && inner[i] != ',' && inner[i] != ']' {
				i++
			}
			item = strings.TrimSpace(inner[start:i])
			if item == "" {
				return nil, frontmatterErr(lineNum, "empty element in inline list")
			}
		}
		out = append(out, item)

		for i < n && (inner[i] == ' ' || inner[i] == '\t') {
			i++
		}
		if i >= n {
			return nil, frontmatterErr(lineNum, "unterminated inline list (missing ])")
		}
		if inner[i] == ',' {
			i++
			continue
		}
		if inner[i] == ']' {
			rest := strings.TrimSpace(inner[i+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return nil, frontmatterErr(lineNum, "unexpected trailing content after inline list")
			}
			return out, nil
		}
		return nil, frontmatterErr(lineNum, "expected ',' or ']' in inline list")
	}
}

func parseDoubleQuoted(s string, lineNum int) (string, string, error) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			i++
			if i >= len(s) {
				return "", "", frontmatterErr(lineNum, "unterminated escape sequence in double-quoted string")
			}
			switch s[i] {
			case '"':
				b.WriteByte('"')
			case '\\':
				b.WriteByte('\\')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			default:
				return "", "", frontmatterErr(lineNum, "unsupported escape sequence \\"+string(s[i]))
			}
			continue
		}
		if c == '"' {
			return b.String(), s[i+1:], nil
		}
		b.WriteByte(c)
	}
	return "", "", frontmatterErr(lineNum, "unterminated double-quoted string")
}

func parseSingleQuoted(s string, lineNum int) (string, string, error) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '\'' {
			if i+1 < len(s) && s[i+1] == '\'' {
				b.WriteByte('\'')
				i++
				continue
			}
			return b.String(), s[i+1:], nil
		}
		b.WriteByte(c)
	}
	return "", "", frontmatterErr(lineNum, "unterminated single-quoted string")
}

func stripInlineComment(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i])
		}
	}
	return strings.TrimSpace(s)
}
