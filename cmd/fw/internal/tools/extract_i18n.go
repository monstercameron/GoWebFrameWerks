package tools

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

const fwI18nPkgPath = "github.com/monstercameron/GoWebFrameWerks/i18n"

const (
	// I18nKindMessage identifies keys extracted from i18n.T and i18n.BindT.
	I18nKindMessage = "message"
	// I18nKindPlural identifies keys extracted from i18n.Plural and i18n.BindPlural.
	I18nKindPlural = "plural"
	// I18nKindSelect identifies keys extracted from i18n.Select and i18n.BindSelect.
	I18nKindSelect = "select"
	// I18nKindOrdinal identifies keys extracted from i18n.Ordinal and i18n.BindOrdinal.
	I18nKindOrdinal = "ordinal"
)

var i18nHelperKinds = map[string]string{
	"T":           I18nKindMessage,
	"BindT":       I18nKindMessage,
	"Plural":      I18nKindPlural,
	"BindPlural":  I18nKindPlural,
	"Select":      I18nKindSelect,
	"BindSelect":  I18nKindSelect,
	"Ordinal":     I18nKindOrdinal,
	"BindOrdinal": I18nKindOrdinal,
}

// ExtractI18nOptions configures `fw extract-i18n`.
type ExtractI18nOptions struct {
	Format  string `json:"format,omitempty"`  // "xliff" (default) or "json"
	OutPath string `json:"outPath,omitempty"` // default: messages.xlf or messages.json
	Locale  string `json:"locale,omitempty"`  // default: "en"
}

// ExtractedMessage represents a single deduplicated i18n key and its call sites.
type ExtractedMessage struct {
	Key       string   `json:"key"`
	Kind      string   `json:"kind"`
	Kinds     []string `json:"kinds,omitempty"`
	Locations []string `json:"locations"`
}

// ExtractI18nResult summarizes an `fw extract-i18n` run.
type ExtractI18nResult struct {
	Format       string             `json:"format"`
	Locale       string             `json:"locale"`
	OutFile      string             `json:"outFile"`
	FilesScanned int                `json:"filesScanned"`
	TotalKeys    int                `json:"totalKeys"`
	Entries      []ExtractedMessage `json:"entries"`
	Content      string             `json:"content,omitempty"`
}

// I18nJSONCatalog is the translator-ready JSON output schema.
type I18nJSONCatalog struct {
	Locale    string                       `json:"locale"`
	Messages  map[string]string            `json:"messages"`
	Plurals   map[string]map[string]string `json:"plurals"`
	Selects   map[string]map[string]string `json:"selects"`
	Ordinals  map[string]map[string]string `json:"ordinals"`
	Locations map[string][]string          `json:"locations"`
}

type xliffDoc struct {
	XMLName xml.Name  `xml:"xliff"`
	Version string    `xml:"version,attr"`
	XMLNS   string    `xml:"xmlns,attr"`
	File    xliffFile `xml:"file"`
}

type xliffFile struct {
	SourceLanguage string           `xml:"source-language,attr"`
	Datatype       string           `xml:"datatype,attr"`
	Original       string           `xml:"original,attr"`
	Body           []xliffTransUnit `xml:"body>trans-unit"`
}

type xliffTransUnit struct {
	ID     string    `xml:"id,attr"`
	Source string    `xml:"source"`
	Note   xliffNote `xml:"note"`
}

type xliffNote struct {
	From string `xml:"from,attr,omitempty"`
	Text string `xml:",chardata"`
}

type extractedAccumulator struct {
	kinds map[string]bool
	locs  map[string]bool
}

// ExtractI18n AST-walks all non-test .go files under projectDir, extracts
// string-literal translation keys from i18n.{T,BindT,Plural,BindPlural,Select,BindSelect,Ordinal,BindOrdinal},
// and writes either an XLIFF 1.2 or JSON catalog file.
func ExtractI18n(projectDir string, opts ExtractI18nOptions) (ExtractI18nResult, error) {
	var res ExtractI18nResult

	if strings.TrimSpace(projectDir) == "" {
		projectDir = "."
	}
	absRoot, err := filepath.Abs(projectDir)
	if err != nil {
		return res, fmt.Errorf("resolve project dir %q: %w", projectDir, err)
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return res, fmt.Errorf("stat project dir %q: %w", projectDir, err)
	}
	if !info.IsDir() {
		return res, fmt.Errorf("extract-i18n target %q is not a directory", projectDir)
	}

	format := strings.ToLower(strings.TrimSpace(opts.Format))
	if format == "" {
		format = "xliff"
	}
	if format == "xlf" {
		format = "xliff"
	}
	if format != "xliff" && format != "json" {
		return res, fmt.Errorf("unsupported format %q (expected \"xliff\" or \"json\")", opts.Format)
	}

	locale := strings.TrimSpace(opts.Locale)
	if locale == "" {
		locale = "en"
	}

	outPath := strings.TrimSpace(opts.OutPath)
	if outPath == "" {
		if format == "json" {
			outPath = filepath.Join(absRoot, "messages.json")
		} else {
			outPath = filepath.Join(absRoot, "messages.xlf")
		}
	} else if !filepath.IsAbs(outPath) {
		outPath = filepath.Join(absRoot, outPath)
	}

	found := make(map[string]*extractedAccumulator)
	fset := token.NewFileSet()
	filesScanned := 0

	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == "node_modules" || name == "dist" || name == "site-dist" {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}

		src, readErr := os.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("read %q: %w", path, readErr)
		}
		if shouldSkipBuildTagSource(src) {
			return nil
		}

		f, parseErr := parser.ParseFile(fset, path, src, 0)
		if parseErr != nil {
			return fmt.Errorf("parse %q: %w", path, parseErr)
		}
		filesScanned++

		i18nAliases, i18nDot := importIdents(f, fwI18nPkgPath, false)
		if len(i18nAliases) == 0 && !i18nDot {
			return nil
		}

		rel, relErr := filepath.Rel(absRoot, path)
		if relErr != nil {
			rel = path
		}
		relSlash := filepath.ToSlash(rel)

		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			fnName, matched := matchI18nHelperCall(call, i18nAliases, i18nDot)
			if !matched {
				return true
			}
			kind, ok := i18nHelperKinds[fnName]
			if !ok {
				return true
			}
			key, ok := extractStaticStringExpr(call.Args[1])
			if !ok || key == "" {
				return true
			}

			pos := fset.Position(call.Pos())
			loc := fmt.Sprintf("%s:%d", relSlash, pos.Line)
			acc, exists := found[key]
			if !exists {
				acc = &extractedAccumulator{
					kinds: make(map[string]bool),
					locs:  make(map[string]bool),
				}
				found[key] = acc
			}
			acc.kinds[kind] = true
			acc.locs[loc] = true
			return true
		})
		return nil
	})
	if err != nil {
		return res, err
	}

	keys := make([]string, 0, len(found))
	for k := range found {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	entries := make([]ExtractedMessage, 0, len(keys))
	for _, k := range keys {
		acc := found[k]
		kinds := make([]string, 0, len(acc.kinds))
		for kind := range acc.kinds {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)

		locs := make([]string, 0, len(acc.locs))
		for loc := range acc.locs {
			locs = append(locs, loc)
		}
		sort.Strings(locs)

		entries = append(entries, ExtractedMessage{
			Key:       k,
			Kind:      kinds[0],
			Kinds:     kinds,
			Locations: locs,
		})
	}

	var encoded []byte
	switch format {
	case "xliff":
		encoded, err = renderXLIFF12(locale, entries)
	case "json":
		encoded, err = renderI18nJSON(locale, entries)
	}
	if err != nil {
		return res, err
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return res, fmt.Errorf("create output directory for %q: %w", outPath, err)
	}
	if err := os.WriteFile(outPath, encoded, 0o644); err != nil {
		return res, fmt.Errorf("write %q: %w", outPath, err)
	}

	outRel := filepath.ToSlash(outPath)
	if r, relErr := filepath.Rel(absRoot, outPath); relErr == nil && !strings.HasPrefix(r, "..") {
		outRel = filepath.ToSlash(r)
	}

	res = ExtractI18nResult{
		Format:       format,
		Locale:       locale,
		OutFile:      outRel,
		FilesScanned: filesScanned,
		TotalKeys:    len(entries),
		Entries:      entries,
		Content:      string(encoded),
	}
	return res, nil
}

func matchI18nHelperCall(call *ast.CallExpr, aliases map[string]bool, dot bool) (string, bool) {
	switch fn := unwrapGenericFun(call.Fun).(type) {
	case *ast.SelectorExpr:
		id, ok := fn.X.(*ast.Ident)
		if !ok || !aliases[id.Name] {
			return "", false
		}
		if _, known := i18nHelperKinds[fn.Sel.Name]; known {
			return fn.Sel.Name, true
		}
	case *ast.Ident:
		if dot {
			if _, known := i18nHelperKinds[fn.Name]; known {
				return fn.Name, true
			}
		}
	}
	return "", false
}

func renderXLIFF12(locale string, entries []ExtractedMessage) ([]byte, error) {
	if !isXMLText(locale) {
		return nil, fmt.Errorf("xliff: locale has a character XML 1.0 does not allow")
	}
	units := make([]xliffTransUnit, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		// Duplicate trans-unit ids are invalid XLIFF, and the XML encoder silently
		// rewrites characters outside XML 1.0 to U+FFFD, which would change the key.
		if _, dup := seen[e.Key]; dup {
			return nil, fmt.Errorf("xliff: duplicate message key %q", e.Key)
		}
		seen[e.Key] = struct{}{}
		if !isXMLText(e.Key) {
			return nil, fmt.Errorf("xliff: message key %q has a character XML 1.0 does not allow", e.Key)
		}
		kindLabel := strings.Join(e.Kinds, ", ")
		noteText := fmt.Sprintf("kind: %s; locations: %s", kindLabel, strings.Join(e.Locations, ", "))
		if !isXMLText(noteText) {
			return nil, fmt.Errorf("xliff: note for key %q has a character XML 1.0 does not allow", e.Key)
		}
		units = append(units, xliffTransUnit{
			ID:     e.Key,
			Source: e.Key,
			Note: xliffNote{
				From: "description",
				Text: noteText,
			},
		})
	}
	doc := xliffDoc{
		Version: "1.2",
		XMLNS:   "urn:oasis:names:tc:xliff:document:1.2",
		File: xliffFile{
			SourceLanguage: locale,
			Datatype:       "plaintext",
			Original:       "gowebframewerks",
			Body:           units,
		},
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	body, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal xliff: %w", err)
	}
	buf.Write(body)
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func renderI18nJSON(locale string, entries []ExtractedMessage) ([]byte, error) {
	cat := I18nJSONCatalog{
		Locale:    locale,
		Messages:  make(map[string]string),
		Plurals:   make(map[string]map[string]string),
		Selects:   make(map[string]map[string]string),
		Ordinals:  make(map[string]map[string]string),
		Locations: make(map[string][]string),
	}
	for _, e := range entries {
		for _, kind := range e.Kinds {
			switch kind {
			case I18nKindMessage:
				cat.Messages[e.Key] = e.Key
			case I18nKindPlural:
				cat.Plurals[e.Key] = map[string]string{"one": "", "other": ""}
			case I18nKindSelect:
				cat.Selects[e.Key] = map[string]string{"other": ""}
			case I18nKindOrdinal:
				cat.Ordinals[e.Key] = map[string]string{"one": "", "two": "", "few": "", "other": ""}
			}
		}
		locsCopy := make([]string, len(e.Locations))
		copy(locsCopy, e.Locations)
		cat.Locations[e.Key] = locsCopy
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cat); err != nil {
		return nil, fmt.Errorf("marshal i18n json catalog: %w", err)
	}
	return buf.Bytes(), nil
}

// isXMLText reports whether s is valid UTF-8 made only of characters XML 1.0
// allows, so encoding/xml will emit it unchanged.
func isXMLText(s string) bool {
	for _, r := range s {
		if r == utf8.RuneError {
			return false
		}
		switch {
		case r == '\t', r == '\n', r == '\r':
		case r >= 0x20 && r <= 0xD7FF:
		case r >= 0xE000 && r <= 0xFFFD:
		case r >= 0x10000 && r <= 0x10FFFF:
		default:
			return false
		}
	}
	return true
}
