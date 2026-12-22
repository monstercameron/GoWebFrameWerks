package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cssFixture is a page rendered by the framework (app/css_source_fixture_test.go
// regenerates it): a :root token block, a reset, an app global, and one widget.
const cssFixture = "testdata/cssources"

func sumRows(t *testing.T, rep CSSSourceReport) int64 {
	t.Helper()
	var sum int64
	for _, r := range rep.Rows {
		sum += r.RawBytes
	}
	return sum
}

func rowBytes(rep CSSSourceReport, source string) int64 {
	for _, r := range rep.Rows {
		if r.Source == source {
			return r.RawBytes
		}
	}
	return -1
}

func TestClassifyCSSSourcesEveryByte(t *testing.T) {
	css := `@layer fw-reset, fw-tokens;@import url("x.css");@layer fw-tokens{:root{--accent:#111}}` +
		`@layer fw-reset{[hidden]{display:none!important}}@layer fw-base-state{nav a{color:red}}` +
		`@layer fw-base{.fw-8ae30b9a5ea17ee8{padding:12px;color:blue}}` +
		`@keyframes spin{from{transform:none}to{transform:rotate(1turn)}}` +
		`/* a comment with { braces } */ [data-fw="x"]{--gap:8px}`
	got := ClassifyCSS(css)
	var sum int64
	for _, s := range cssSourceOrder {
		sum += got[s]
	}
	if sum != int64(len(css)) {
		t.Fatalf("sources sum to %d, stylesheet is %d bytes: %+v", sum, len(css), got)
	}
	if got[CSSSourceTokens] == 0 || got[CSSSourceWidgets] == 0 || got[CSSSourceAppGlobal] == 0 || got[CSSSourceOther] == 0 {
		t.Fatalf("a source got no bytes: %+v", got)
	}
	widget := ".fw-8ae30b9a5ea17ee8{padding:12px;color:blue}"
	if got[CSSSourceWidgets] != int64(len(widget)) {
		t.Fatalf("widgets = %d, want the one class rule (%d bytes)", got[CSSSourceWidgets], len(widget))
	}
}

func TestClassifyCSSTokensByShape(t *testing.T) {
	// A :root or SSR initial-value block with only custom properties is tokens,
	// even outside the fw-tokens layer. A mixed block is an app global.
	tokens := ":root{--a:1;--b:2}"
	if got := ClassifyCSS(tokens); got[CSSSourceTokens] != int64(len(tokens)) {
		t.Fatalf("custom-property block: %+v", got)
	}
	mixed := "main{--a:1;color:red}"
	if got := ClassifyCSS(mixed); got[CSSSourceAppGlobal] != int64(len(mixed)) {
		t.Fatalf("mixed block: %+v", got)
	}
}

func TestClassifyCSSUnterminatedIsOther(t *testing.T) {
	css := "@layer fw-base{.fw-0123456789abcdef{color:red}"
	got := ClassifyCSS(css)
	var sum int64
	for _, v := range got {
		sum += v
	}
	if sum != int64(len(css)) {
		t.Fatalf("unterminated input: sum %d, want %d", sum, len(css))
	}
}

func TestMeasureCSSPageInlineFixture(t *testing.T) {
	rep := MeasureCSSPage(context.Background(), filepath.Join(cssFixture, "inline"))
	if !rep.Complete || len(rep.Notes) != 0 {
		t.Fatalf("inline fixture: complete=%v notes=%v", rep.Complete, rep.Notes)
	}
	if len(rep.Files) != 1 || rep.Files[0].Role != "inline" {
		t.Fatalf("files = %+v, want one inline <style>", rep.Files)
	}
	if sumRows(t, rep) != rep.TotalRawBytes {
		t.Fatalf("rows sum to %d, served CSS is %d", sumRows(t, rep), rep.TotalRawBytes)
	}
	if rep.TotalRawBytes != rep.Files[0].RawBytes {
		t.Fatalf("total %d != inline bytes %d", rep.TotalRawBytes, rep.Files[0].RawBytes)
	}
	if rowBytes(rep, CSSSourceTokens) <= 0 || rowBytes(rep, CSSSourceWidgets) <= 0 || rowBytes(rep, CSSSourceAppGlobal) <= 0 {
		t.Fatalf("expected tokens, widgets and app globals to be measured: %+v", rep.Rows)
	}
	for _, r := range rep.Rows {
		if r.GzipBytes <= 0 {
			t.Fatalf("row %s has no gzip size: %+v", r.Source, r)
		}
	}
}

func TestMeasureCSSPageExternalFixtureFollowsLink(t *testing.T) {
	inline := MeasureCSSPage(context.Background(), filepath.Join(cssFixture, "inline"))
	ext := MeasureCSSPage(context.Background(), filepath.Join(cssFixture, "external"))
	if !ext.Complete {
		t.Fatalf("external fixture incomplete: %v", ext.Notes)
	}
	var roles []string
	for _, f := range ext.Files {
		roles = append(roles, f.Role)
	}
	if strings.Join(roles, ",") != "inline,external" {
		t.Fatalf("files roles = %v, want inline then external", roles)
	}
	if sumRows(t, ext) != ext.TotalRawBytes {
		t.Fatalf("external rows sum to %d, served CSS is %d", sumRows(t, ext), ext.TotalRawBytes)
	}
	// The same app with WithExternalCSS serves the same rules, so the external
	// page's total is its inline block plus the sheet, and the tokens and app
	// globals it moved are still counted.
	if ext.TotalRawBytes <= inline.Files[0].RawBytes {
		t.Fatalf("external total %d does not include the sheet", ext.TotalRawBytes)
	}
	if rowBytes(ext, CSSSourceTokens) != rowBytes(inline, CSSSourceTokens) {
		t.Fatalf("tokens differ between inline (%d) and external (%d)", rowBytes(inline, CSSSourceTokens), rowBytes(ext, CSSSourceTokens))
	}
}

func TestMeasureCSSPageURLFollowsLink(t *testing.T) {
	root, err := filepath.Abs(filepath.Join(cssFixture, "external"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(root)))
	defer srv.Close()
	local := MeasureCSSPage(context.Background(), root)
	remote := MeasureCSSPage(context.Background(), srv.URL+"/")
	if !remote.Complete {
		t.Fatalf("URL page incomplete: %v", remote.Notes)
	}
	if remote.TotalRawBytes != local.TotalRawBytes {
		t.Fatalf("URL total %d != directory total %d", remote.TotalRawBytes, local.TotalRawBytes)
	}
	if sumRows(t, remote) != remote.TotalRawBytes {
		t.Fatalf("URL rows do not sum to the total")
	}
}

func TestMeasureCSSPageMissingSheetIsIncomplete(t *testing.T) {
	dir := t.TempDir()
	page := `<!DOCTYPE html><html><head><link rel="stylesheet" href="/_fw/assets/app.0123456789abcdef.css"><style>@layer fw-tokens{:root{--a:1}}</style></head></html>`
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	rep := MeasureCSSPage(context.Background(), dir)
	if rep.Complete {
		t.Fatal("a missing external sheet reported as complete")
	}
	if len(rep.Notes) == 0 || !strings.Contains(rep.Notes[0], "not found") {
		t.Fatalf("notes do not name the missing sheet: %v", rep.Notes)
	}
}

func TestMeasureCSSPageNoPageSaysWhatToPass(t *testing.T) {
	rep := MeasureCSSPage(context.Background(), "")
	if len(rep.Rows) != 0 || rep.TotalRawBytes != 0 {
		t.Fatalf("no page measured something: %+v", rep)
	}
	if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "--page") {
		t.Fatalf("note does not name the option: %v", rep.Notes)
	}
	if out := SizeTable(SizeReport{CSS: &rep}); !strings.Contains(out, "--page") || strings.Contains(out, "TOTAL") {
		t.Fatalf("table for no page: %q", out)
	}
}

func TestSizeTableCSSRowsAndTotal(t *testing.T) {
	rep := MeasureCSSPage(context.Background(), filepath.Join(cssFixture, "external"))
	out := SizeTable(SizeReport{CSS: &rep})
	for _, want := range []string{"CSS SOURCE", "tokens", "widgets", "appGlobals", "other", "TOTAL", "gzip per source"} {
		if !strings.Contains(out, want) {
			t.Fatalf("table lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "warning:") {
		t.Fatalf("balanced table warns:\n%s", out)
	}
}
