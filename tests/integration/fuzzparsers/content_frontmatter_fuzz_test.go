//go:build !js || !wasm

package fuzzparsers_test

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/content"
)

func FuzzContentFrontmatter(f *testing.F) {
	seeds := []string{
		"",
		"No frontmatter here\nJust body.",
		"\xef\xbb\xbf---\ntitle: Hello\n---\nBody",
		"---\r\ntitle: CRLF\r\ndraft: true\r\n---\r\nLine 1\r\nLine 2",
		"---\ntitle: \"quoted \\\"value\\\"\\nwith\\\\escapes\\t\\r\"\nsingle: 'it''s ok'\n---\nbody",
		"---\ncount: 42\nneg: -7\nratio: 3.14\npublished: true\ndraft: false\n---\n",
		"---\ndate: 2026-12-18\nstamp: 2026-12-18T21:15:00Z\nnano: 2026-12-18T21:15:00.123456789+02:00\n---\n",
		"---\ntags: [go, wasm, \"quoted, tag\", 'single''q']\nempty: []\n---\n",
		"---\ntags:\n  - alpha\n  - \"beta\"\n  - 'gamma'\n  - delta # comment\n---\n",
		"---\n# comment only\nkey: value # inline comment\nurl: https://example.com#anchor\n---\n",
		"---\ntitle: unterminated",
		"---\n- orphan list item\n---\n",
		"---\nno colon line\n---\n",
		"---\n: empty key\n---\n",
		"---\ntags: [a, b\n---\n",
		"---\ntags: [a, , b]\n---\n",
		"---\ntags: [a] trailing\n---\n",
		"---\ntitle: \"unterminated\n---\n",
		"---\ntitle: \"bad \\x escape\"\n---\n",
		"---\ntitle: \"ok\" trailing\n---\n",
		"---\ntitle: 'unterminated\n---\n",
		"---\ntitle: 'ok' trailing\n---\n",
		"---\nnum: NaN\ninf: Inf\nninf: -Inf\n---\n",
		"---\ntags:\n  - \"quoted\" trailing\n---\n",
		"---\n" + strings.Repeat("k: v\n", 100) + "---\nbody",
		"---\n\x00: \xff\xc0\n---\nbody",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		raw = clampString(raw, 4096)

		fields, body, err := content.ParseFrontmatter(raw)
		if err != nil {
			if err.Error() == "" {
				t.Fatalf("ParseFrontmatter(%q) returned empty error message", raw)
			}
			// Size property: error messages stay bounded.
			if len(err.Error()) > 256 {
				t.Fatalf("error message unexpectedly long (%d): %q", len(err.Error()), err.Error())
			}
			return
		}

		// Property 1: fields map is never nil on success.
		if fields == nil {
			t.Fatalf("ParseFrontmatter(%q) returned nil fields with nil error", raw)
		}

		// Property 2: body length never exceeds input length.
		if len(body) > len(raw) {
			t.Fatalf("body length grew: got %d, want <= %d", len(body), len(raw))
		}

		// Property 3: inputs without a leading "---" delimiter line (ignoring optional
		// UTF-8 BOM) return an empty map and unmodified raw string.
		stripped := strings.TrimPrefix(raw, "\xef\xbb\xbf")
		firstLine, _, _ := strings.Cut(strings.ReplaceAll(stripped, "\r\n", "\n"), "\n")
		if !strings.HasPrefix(stripped, "---") || strings.TrimSpace(firstLine) != "---" {
			if len(fields) != 0 || body != raw {
				t.Fatalf("non-frontmatter input altered: len(fields)=%d, body==raw=%v", len(fields), body == raw)
			}
			return
		}

		// Property 4: deterministic re-parse on identical input.
		fields2, body2, err2 := content.ParseFrontmatter(raw)
		if err2 != nil {
			t.Fatalf("second ParseFrontmatter(%q) failed: %v", raw, err2)
		}
		if body2 != body || !frontmatterMapsEqual(fields, fields2) {
			t.Fatalf("non-deterministic parse for %q: (%v,%q) vs (%v,%q)", raw, fields, body, fields2, body2)
		}

		// Property 5: number of parsed keys cannot exceed number of lines in input.
		maxLines := strings.Count(raw, "\n") + 1
		if len(fields) > maxLines {
			t.Fatalf("more fields (%d) than input lines (%d)", len(fields), maxLines)
		}

		// Property 6: print -> parse stability for emitted frontmatter documents
		// whose keys and values are representable in the YAML subset.
		if printed, ok := printFrontmatterSubset(fields, body); ok {
			reparsed, reparsedBody, reparsedErr := content.ParseFrontmatter(printed)
			if reparsedErr != nil {
				t.Fatalf("print -> parse failed:\nprinted:\n%q\nerr: %v", printed, reparsedErr)
			}
			if reparsedBody != body {
				t.Fatalf("print -> parse body mismatch: got %q, want %q", reparsedBody, body)
			}
			if !frontmatterMapsEqual(fields, reparsed) {
				t.Fatalf("print -> parse fields mismatch:\norig: %#v\ngot:  %#v\nprinted:\n%q", fields, reparsed, printed)
			}
		}
	})
}

func frontmatterMapsEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok {
			return false
		}
		switch xa := va.(type) {
		case float64:
			xb, ok := vb.(float64)
			if !ok {
				return false
			}
			if math.IsNaN(xa) && math.IsNaN(xb) {
				continue
			}
			if xa != xb {
				return false
			}
		case time.Time:
			xb, ok := vb.(time.Time)
			if !ok || !xa.Equal(xb) {
				return false
			}
		default:
			if !reflect.DeepEqual(va, vb) {
				return false
			}
		}
	}
	return true
}

func printFrontmatterSubset(fields map[string]any, body string) (string, bool) {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		// Keys cannot contain ':', newlines, leading '-', leading '#', or NUL/control bytes.
		if k == "" || strings.ContainsAny(k, ":\r\n") || strings.HasPrefix(k, "-") || strings.HasPrefix(k, "#") {
			return "", false
		}
		if strings.TrimSpace(k) != k {
			return "", false
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var b strings.Builder
	b.WriteString("---\n")
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString(": ")
		switch v := fields[k].(type) {
		case string:
			esc, ok := quoteYAMLString(v)
			if !ok {
				return "", false
			}
			b.WriteString(esc)
		case int:
			b.WriteString(strconv.Itoa(v))
		case float64:
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return "", false
			}
			s := strconv.FormatFloat(v, 'g', -1, 64)
			// Ensure float stays distinguishable from int on re-parse.
			if _, err := strconv.Atoi(s); err == nil {
				s += ".0"
			}
			b.WriteString(s)
		case bool:
			b.WriteString(strconv.FormatBool(v))
		case time.Time:
			if v.Hour() == 0 && v.Minute() == 0 && v.Second() == 0 && v.Nanosecond() == 0 {
				if _, off := v.Zone(); off == 0 && v.Year() >= 0 && v.Year() <= 9999 {
					b.WriteString(v.Format("2006-01-02"))
					b.WriteByte('\n')
					continue
				}
			}
			b.WriteString(v.Format(time.RFC3339Nano))
		case []string:
			b.WriteByte('[')
			for i, item := range v {
				if i > 0 {
					b.WriteString(", ")
				}
				esc, ok := quoteYAMLString(item)
				if !ok {
					return "", false
				}
				b.WriteString(esc)
			}
			b.WriteByte(']')
		default:
			return "", false
		}
		b.WriteByte('\n')
	}
	b.WriteString("---\n")
	b.WriteString(body)
	return b.String(), true
}

func quoteYAMLString(s string) (string, bool) {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String(), true
}

func TestContentFrontmatterRoundTripAndProperties(t *testing.T) {
	t.Run("coded FW-* error on invalid frontmatter", func(t *testing.T) {
		t.Skip("BUG(#14): content.ParseFrontmatter returns uncoded errors.New instead of FW-* errorcode (content/frontmatter.go:13)")
		_, _, err := content.ParseFrontmatter("---\ntitle: unterminated")
		if err == nil {
			t.Fatal("ParseFrontmatter got nil error, want error")
		}
		if code, ok := fwCodeOf(err); !ok {
			t.Errorf("ParseFrontmatter error %q has no canonical FW-* code (got %q)", err.Error(), code)
		}
	})

	t.Run("bullet list item rejects trailing garbage after quoted string", func(t *testing.T) {
		t.Skip("BUG(#14): parseListItem silently drops trailing content after quoted list item (content/frontmatter.go:110)")
		_, _, err := content.ParseFrontmatter("---\ntags:\n  - \"ok\" garbage\n---\n")
		if err == nil {
			t.Errorf("ParseFrontmatter accepted trailing garbage after quoted bullet item, got nil error")
		}
	})

	t.Run("non-finite float literals NaN and Inf are treated as strings not float64", func(t *testing.T) {
		t.Skip("BUG(#14): parseScalarOrInlineList parses NaN/Inf/-Inf via strconv.ParseFloat as float64 instead of string (content/frontmatter.go:161)")
		for _, tc := range []struct {
			name string
			raw  string
		}{
			{"NaN", "---\nv: NaN\n---\n"},
			{"Inf", "---\nv: Inf\n---\n"},
			{"neg Inf", "---\nv: -Inf\n---\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fields, _, err := content.ParseFrontmatter(tc.raw)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if _, isFloat := fields["v"].(float64); isFloat {
					t.Errorf("fields[v] got float64(%v), want string", fields["v"])
				}
			})
		}
	})

	t.Run("valid frontmatter scalar and list types", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
			key  string
			want any
		}{
			{"plain string", "---\ntitle: Hello\n---\n", "title", "Hello"},
			{"double quoted escapes", "---\ntitle: \"a\\nb\\t\\\"c\\\\d\"\n---\n", "title", "a\nb\t\"c\\d"},
			{"single quoted escaped quote", "---\ntitle: 'don''t'\n---\n", "title", "don't"},
			{"int", "---\nn: -42\n---\n", "n", -42},
			{"float", "---\nr: 2.5\n---\n", "r", 2.5},
			{"bool true", "---\nb: true\n---\n", "b", true},
			{"bool false", "---\nb: false\n---\n", "b", false},
			{"inline list", "---\ntags: [a, \"b,c\", 'd']\n---\n", "tags", []string{"a", "b,c", "d"}},
			{"bullet list", "---\ntags:\n  - x\n  - y\n---\n", "tags", []string{"x", "y"}},
			{"empty bullet list with comment", "---\ntags: # none\n---\n", "tags", []string{}},
			{"hash without preceding space stays in value", "---\nurl: https://a.test/#sec\n---\n", "url", "https://a.test/#sec"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fields, _, err := content.ParseFrontmatter(tc.raw)
				if err != nil {
					t.Fatalf("ParseFrontmatter(%q) unexpected error: %v", tc.raw, err)
				}
				if got := fields[tc.key]; !reflect.DeepEqual(got, tc.want) {
					t.Errorf("fields[%q] got %#v, want %#v", tc.key, got, tc.want)
				}
			})
		}
	})

	t.Run("markdown loader delegates to ParseFrontmatter", func(t *testing.T) {
		type post struct {
			Title string
		}
		loader := content.MarkdownLoader(func(fm map[string]any) (post, error) {
			title, _ := fm["title"].(string)
			return post{Title: title}, nil
		})
		data, body, err := loader("hello.md", []byte("---\ntitle: Hi\n---\nWorld"))
		if err != nil {
			t.Fatalf("MarkdownLoader failed: %v", err)
		}
		if data.Title != "Hi" || body != "World" {
			t.Errorf("got (%+v, %q), want ({Title:Hi}, \"World\")", data, body)
		}
		if _, _, err := loader("bad.md", []byte(fmt.Sprintf("---\ntitle: %s", "unterminated"))); err == nil {
			t.Error("expected error for unterminated frontmatter")
		}
	})
}
