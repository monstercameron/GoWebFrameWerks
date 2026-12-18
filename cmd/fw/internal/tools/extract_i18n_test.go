package tools

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestExtractI18nAllHelpersXLIFFAndDeterminism(t *testing.T) {
	dir := t.TempDir()

	writeTestFile(t, filepath.Join(dir, "app.go"), `package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func render(ctx context.Context, n rx.Getter[float64], role rx.Getter[string]) {
	_ = i18n.T(ctx, "hello.world")
	_ = i18n.BindT(ctx, "hello.world")
	_ = i18n.Plural(ctx, "items.count", 3)
	_ = i18n.BindPlural(ctx, "files.count", n)
	_ = i18n.Select(ctx, "user.pronoun", "they")
	_ = i18n.BindSelect(ctx, "user.role", role)
	_ = i18n.Ordinal(ctx, "race.place", 1)
	_ = i18n.BindOrdinal(ctx, "rank.place", n)
	_ = i18n.T(ctx, "escape <tag> & \"quote\"")
	dynamic := "ignored.dynamic"
	_ = i18n.T(ctx, dynamic)
}
`)
	writeTestFile(t, filepath.Join(dir, "pages", "home.go"), `package pages

import (
	"context"

	tr "github.com/monstercameron/GoWebFrameWerks/i18n"
)

func Home(ctx context.Context) string {
	return tr.T(ctx, "hello.world")
}
`)
	// Must be skipped: *_test.go
	writeTestFile(t, filepath.Join(dir, "app_test.go"), `package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
)

func TestIgnored(ctx context.Context) {
	_ = i18n.T(ctx, "should.ignore.test")
}
`)
	// Must be skipped by shouldSkipBuildTagSource (fwexp).
	writeTestFile(t, filepath.Join(dir, "exp.go"), `//go:build fwexp

package main

import "github.com/monstercameron/GoWebFrameWerks/i18n"

func badSyntax( { _ = i18n.T(nil, "should.ignore.exp") }
`)

	res1, err := ExtractI18n(dir, ExtractI18nOptions{
		Format: "xliff",
		Locale: "en-US",
	})
	if err != nil {
		t.Fatalf("ExtractI18n xliff failed: %v", err)
	}
	if res1.Format != "xliff" || res1.Locale != "en-US" {
		t.Fatalf("unexpected format/locale: %+v", res1)
	}
	if res1.TotalKeys != 8 {
		t.Fatalf("TotalKeys = %d, want 8; entries=%+v", res1.TotalKeys, res1.Entries)
	}
	if res1.FilesScanned != 2 {
		t.Fatalf("FilesScanned = %d, want 2", res1.FilesScanned)
	}

	rawXML, err := os.ReadFile(filepath.Join(dir, "messages.xlf"))
	if err != nil {
		t.Fatalf("expected messages.xlf to be written: %v", err)
	}

	// Verify valid XLIFF 1.2 XML round-trip and escaping.
	var parsed xliffDoc
	if err := xml.Unmarshal(rawXML, &parsed); err != nil {
		t.Fatalf("generated XLIFF is invalid XML: %v\n%s", err, string(rawXML))
	}
	if parsed.Version != "1.2" {
		t.Fatalf("xliff version = %q, want 1.2", parsed.Version)
	}
	if parsed.File.SourceLanguage != "en-US" || parsed.File.Datatype != "plaintext" {
		t.Fatalf("unexpected xliff file attrs: %+v", parsed.File)
	}
	if len(parsed.File.Body) != 8 {
		t.Fatalf("trans-unit count = %d, want 8", len(parsed.File.Body))
	}
	if !strings.Contains(string(rawXML), "&lt;tag&gt; &amp; &#34;quote&#34;") &&
		!strings.Contains(string(rawXML), "&lt;tag&gt; &amp; &quot;quote&quot;") {
		t.Fatalf("expected XML-escaped special characters in XLIFF:\n%s", string(rawXML))
	}

	// Verify deduplication and sorted locations for hello.world.
	foundHello := false
	for _, u := range parsed.File.Body {
		if u.ID == "hello.world" {
			foundHello = true
			wantNote := "kind: message; locations: app.go:11, app.go:12, pages/home.go:10"
			if u.Note.Text != wantNote {
				t.Fatalf("hello.world note = %q, want %q", u.Note.Text, wantNote)
			}
		}
		if u.ID == "should.ignore.test" || u.ID == "should.ignore.exp" {
			t.Fatalf("unexpected ignored key extracted: %q", u.ID)
		}
	}
	if !foundHello {
		t.Fatal("missing hello.world trans-unit")
	}

	// Verify byte-for-byte determinism on repeated run.
	res2, err := ExtractI18n(dir, ExtractI18nOptions{
		Format: "xliff",
		Locale: "en-US",
	})
	if err != nil {
		t.Fatalf("second ExtractI18n failed: %v", err)
	}
	if res1.Content != res2.Content {
		t.Fatalf("XLIFF output is not deterministic:\nfirst:\n%s\nsecond:\n%s", res1.Content, res2.Content)
	}
}

func TestExtractI18nJSONCatalog(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "main.go"), `package main

import (
	"context"

	"github.com/monstercameron/GoWebFrameWerks/i18n"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

func view(ctx context.Context, c rx.Getter[float64], s rx.Getter[string]) {
	_ = i18n.T(ctx, "nav.home")
	_ = i18n.BindT(ctx, "nav.about")
	_ = i18n.Plural(ctx, "cart.items", 2)
	_ = i18n.BindPlural(ctx, "inbox.unread", c)
	_ = i18n.Select(ctx, "avatar.alt", "she")
	_ = i18n.BindSelect(ctx, "role.label", s)
	_ = i18n.Ordinal(ctx, "place.finish", 2)
	_ = i18n.BindOrdinal(ctx, "step.order", c)
}
`)

	outPath := filepath.Join(dir, "locales", "en.json")
	res, err := ExtractI18n(dir, ExtractI18nOptions{
		Format:  "json",
		OutPath: outPath,
		Locale:  "en",
	})
	if err != nil {
		t.Fatalf("ExtractI18n json failed: %v", err)
	}
	if res.TotalKeys != 8 {
		t.Fatalf("TotalKeys = %d, want 8", res.TotalKeys)
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("expected output file %q: %v", outPath, err)
	}
	var cat I18nJSONCatalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		t.Fatalf("invalid JSON catalog: %v\n%s", err, string(raw))
	}
	if cat.Locale != "en" {
		t.Fatalf("locale = %q, want en", cat.Locale)
	}
	if len(cat.Messages) != 2 || cat.Messages["nav.home"] != "nav.home" || cat.Messages["nav.about"] != "nav.about" {
		t.Fatalf("unexpected messages: %+v", cat.Messages)
	}
	if len(cat.Plurals) != 2 || cat.Plurals["cart.items"] == nil || cat.Plurals["inbox.unread"] == nil {
		t.Fatalf("unexpected plurals: %+v", cat.Plurals)
	}
	if len(cat.Selects) != 2 || cat.Selects["avatar.alt"] == nil || cat.Selects["role.label"] == nil {
		t.Fatalf("unexpected selects: %+v", cat.Selects)
	}
	if len(cat.Ordinals) != 2 || cat.Ordinals["place.finish"] == nil || cat.Ordinals["step.order"] == nil {
		t.Fatalf("unexpected ordinals: %+v", cat.Ordinals)
	}
	if !reflect.DeepEqual(cat.Locations["nav.home"], []string{"main.go:11"}) {
		t.Fatalf("unexpected nav.home locations: %+v", cat.Locations["nav.home"])
	}
}

func TestExtractI18nInvalidFormat(t *testing.T) {
	dir := t.TempDir()
	if _, err := ExtractI18n(dir, ExtractI18nOptions{Format: "yaml"}); err == nil {
		t.Fatal("expected error for unsupported format")
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}
