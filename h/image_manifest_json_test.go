package h

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseJSONDocumentValues(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want any
	}{
		{"null", "null", nil},
		{"true", "true", true},
		{"false", " false\n", false},
		{"empty array", " [ ] ", []any{}},
		{"empty object", "{}", jsonObject{}},
		{"nested", `{"a":1,"b":[true,null,"x"]}`, jsonObject{
			{key: "a", value: jsonNumber("1")},
			{key: "b", value: []any{true, nil, "x"}},
		}},
		{"numbers kept as text", `[-0, 1.5e+3, 2E-2, 10]`, []any{
			jsonNumber("-0"), jsonNumber("1.5e+3"), jsonNumber("2E-2"), jsonNumber("10"),
		}},
		{"simple escapes", `"\"\\\/\b\f\n\r\t"`, "\"\\/\b\f\n\r\t"},
		{"unicode escape", `"\u0041\u00e9"`, "Aé"},
		{"uppercase hex", `"\u00E9"`, "é"},
		{"surrogate pair", `"\ud83d\ude00"`, "😀"},
		{"raw utf8", `"é😀"`, "é😀"},
		{"lone high surrogate at end", `"\ud83d"`, "\uFFFD"},
		{"lone high surrogate before text", `"\ud83dx"`, "\uFFFDx"},
		{"high surrogate before a non-low escape", `"\ud83d\u0041"`, "\uFFFDA"},
		{"lone low surrogate", `"\udc00"`, "\uFFFD"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseJSONDocument([]byte(tc.in))
			if err != nil {
				t.Fatalf("parseJSONDocument(%q) error %v", tc.in, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseJSONDocument(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

// TestParseJSONDocumentSiblingNesting checks that depth is released when a
// nested array or object closes, so many shallow siblings are not counted as deep.
func TestParseJSONDocumentSiblingNesting(t *testing.T) {
	docs := map[string]string{
		"arrays":  "[" + strings.Repeat("[1],", 200) + "[]]",
		"objects": "[" + strings.Repeat(`{"a":{"b":1}},`, 200) + "{}]",
	}
	for name, doc := range docs {
		if _, err := parseJSONDocument([]byte(doc)); err != nil {
			t.Fatalf("200 sibling %s: %v, want them to parse", name, err)
		}
	}
}

// TestParseJSONDocumentDepthLimit checks the nesting limit at its edge: the
// deepest allowed document parses, and one level more is rejected.
func TestParseJSONDocumentDepthLimit(t *testing.T) {
	atLimit := strings.Repeat("[", jsonMaxDepth) + strings.Repeat("]", jsonMaxDepth)
	if _, err := parseJSONDocument([]byte(atLimit)); err != nil {
		t.Fatalf("depth %d: %v, want it to parse", jsonMaxDepth, err)
	}
	overLimit := strings.Repeat("[", jsonMaxDepth+1) + strings.Repeat("]", jsonMaxDepth+1)
	if _, err := parseJSONDocument([]byte(overLimit)); !errors.Is(err, errJSONSyntax) {
		t.Fatalf("depth %d: error %v, want errJSONSyntax", jsonMaxDepth+1, err)
	}
}

func TestParseJSONDocumentRejectsMalformed(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"only space", "  \t\r\n "},
		{"bad first byte", "x"},
		{"plus sign", "+1"},
		{"leading zero", "01"},
		{"lone minus", "-"},
		{"minus letter", "-a"},
		{"fraction without digit", "1."},
		{"exponent without digit", "1e"},
		{"exponent sign without digit", "1e+"},
		{"fraction and exponent missing", "1.e3"},
		{"truncated true", "tru"},
		{"truncated null", "nul"},
		{"truncated false", "fals"},
		{"word with trailing letter", "nulll"},
		{"trailing data", "{} {}"},
		{"trailing comma in array", "[1,]"},
		{"array missing comma", "[1 2]"},
		{"array unclosed", "[1"},
		{"array truncated after comma", "[1,"},
		{"object unclosed", "{"},
		{"object key without value", `{"a"`},
		{"object key without colon value", `{"a":`},
		{"object value unclosed", `{"a":1`},
		{"object truncated after comma", `{"a":1,`},
		{"object trailing comma", `{"a":1,}`},
		{"object missing colon", `{"a" 1}`},
		{"object missing comma", `{"a":1 "b":2}`},
		{"object non-string key", `{1:2}`},
		{"unterminated string", `"abc`},
		{"string ends after backslash", `"\`},
		{"unknown escape", `"\q"`},
		{"short unicode escape", `"\u12"`},
		{"non-hex unicode escape", `"\u12G4"`},
		{"control byte in string", "\"a\x01b\""},
		{"high surrogate then short escape", `"\ud83d\u12"`},
		{"invalid utf8", "\"\xff\""},
		{"too deep", strings.Repeat("[", jsonMaxDepth+1) + strings.Repeat("]", jsonMaxDepth+1)},
		{"too deep in object", strings.Repeat(`{"a":`, jsonMaxDepth+1) + "1" + strings.Repeat("}", jsonMaxDepth+1)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseJSONDocument([]byte(tc.in))
			if !errors.Is(err, errJSONSyntax) {
				t.Fatalf("parseJSONDocument(%q) = %#v, %v; want errJSONSyntax", tc.in, got, err)
			}
			if got != nil {
				t.Fatalf("parseJSONDocument(%q) returned a value %#v with the error", tc.in, got)
			}
		})
	}
}

func TestParseJSONInt(t *testing.T) {
	tests := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"0", 0, true},
		{"-0", 0, true},
		{"123", 123, true},
		{"-42", -42, true},
		{"999999999999999999", 999999999999999999, true},
		{"-999999999999999999", -999999999999999999, true},
		{"", 0, false},
		{"-", 0, false},
		{"1000000000000000000", 0, false},
		{"1.5", 0, false},
		{"1e3", 0, false},
		{"+1", 0, false},
		{" 1", 0, false},
		{"12a", 0, false},
	}
	for _, tc := range tests {
		got, ok := parseJSONInt(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseJSONInt(%q) = %d, %v; want %d, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestJSONObjectFieldsRejectMissingAndWrongTypes(t *testing.T) {
	var nilObj jsonObject
	if got := nilObj.get("a"); got != nil {
		t.Fatalf("nil object get = %#v, want nil", got)
	}
	obj := jsonObject{
		{key: "s", value: "text"},
		{key: "n", value: jsonNumber("7")},
		{key: "frac", value: jsonNumber("7.5")},
		{key: "b", value: true},
		{key: "nul", value: nil},
	}
	if s, ok := obj.stringField("n"); ok || s != "" {
		t.Errorf("stringField on a number = %q, %v; want empty, false", s, ok)
	}
	if s, ok := obj.stringField("missing"); ok || s != "" {
		t.Errorf("stringField on a missing key = %q, %v; want empty, false", s, ok)
	}
	if s, ok := obj.stringField("s"); !ok || s != "text" {
		t.Errorf("stringField = %q, %v; want text, true", s, ok)
	}
	if obj.boolField("s") || obj.boolField("missing") || obj.boolField("nul") {
		t.Error("boolField reported true for a non-bool or missing value")
	}
	if !obj.boolField("b") {
		t.Error("boolField on true = false")
	}
	if v, ok := obj.intField("s"); ok || v != 0 {
		t.Errorf("intField on a string = %d, %v; want 0, false", v, ok)
	}
	if v, ok := obj.intField("missing"); ok || v != 0 {
		t.Errorf("intField on a missing key = %d, %v; want 0, false", v, ok)
	}
	if v, ok := obj.intField("frac"); ok || v != 0 {
		t.Errorf("intField on a fraction = %d, %v; want 0, false", v, ok)
	}
	if v, ok := obj.intField("n"); !ok || v != 7 {
		t.Errorf("intField = %d, %v; want 7, true", v, ok)
	}
}

func TestAsciiEqualFold(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"", "", true},
		{"q", "Q", true},
		{"Q", "q", true},
		{"IMAGE/AVIF", "image/avif", true},
		{"image/AVIF", "IMAGE/avif", true},
		{"image/avif", "image/webp", false},
		{"image/avif", "image/avi", false},
		{"a-b", "A-B", true},
		{"a_b", "A-B", false},
		{"@", "`", false},
		{"[", "{", false},
	}
	for _, tc := range tests {
		if got := asciiEqualFold(tc.a, tc.b); got != tc.want {
			t.Errorf("asciiEqualFold(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseImageManifestRejectsBadNumbers(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{"negative entry width", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":-1,"height":1,"variants":[]}]}`},
		{"string height", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1,"height":"1","variants":[]}]}`},
		{"exponent width", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1e3,"height":1,"variants":[]}]}`},
		{"overflowing width", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1000000000000000000,"height":1,"variants":[]}]}`},
		{"zero variant width", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1,"height":1,"variants":[{"format":"jpeg","width":0,"height":1,"file":"x.jpg"}]}]}`},
		{"negative variant height", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1,"height":1,"variants":[{"format":"jpeg","width":1,"height":-1,"file":"x.jpg"}]}]}`},
		{"missing variant format", `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":1,"height":1,"variants":[{"width":1,"height":1,"file":"x.jpg"}]}]}`},
		{"schema version as string", `{"schemaVersion":"1","entries":[]}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := ParseImageManifest([]byte(tc.data))
			if err == nil {
				t.Fatalf("ParseImageManifest accepted %s: %v", tc.data, m.Entries())
			}
		})
	}
}

func TestParseImageManifestEmptyAndOptionalFields(t *testing.T) {
	m, err := ParseImageManifest([]byte(`{"schemaVersion":1,"entries":[]}`))
	if err != nil {
		t.Fatalf("empty manifest: %v", err)
	}
	if n := len(m.Entries()); n != 0 {
		t.Fatalf("empty manifest entries = %d, want 0", n)
	}
	if _, ok := m.Lookup("img/a.jpg"); ok {
		t.Fatal("empty manifest found an entry")
	}

	// A missing or negative byte count is not an error; it reads as zero.
	data := `{"schemaVersion":1,"entries":[{"source":"a.jpg","width":2,"height":2,"variants":[
	  {"format":"jpeg","width":2,"height":2,"file":"x.jpg"},
	  {"format":"webp","width":2,"height":2,"file":"y.webp","bytes":-5}]}]}`
	m, err = ParseImageManifest([]byte(data))
	if err != nil {
		t.Fatalf("optional bytes: %v", err)
	}
	e, _ := m.Lookup("a.jpg")
	if len(e.Variants) != 2 || e.Variants[0].Bytes != 0 || e.Variants[1].Bytes != 0 {
		t.Fatalf("variants = %+v, want two variants with zero bytes", e.Variants)
	}
}
