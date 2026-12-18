package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateCustomElementTag(t *testing.T) {
	valid := []string{"fw-counter", "my-chart.v2", "a-b", "x-1_2"}
	for _, tag := range valid {
		if err := ValidateCustomElementTag(tag); err != nil {
			t.Errorf("expected %q to be valid, got error: %v", tag, err)
		}
	}

	invalid := []string{
		"",
		"counter",        // missing hyphen
		"Fw-counter",     // uppercase
		"fw-Counter",     // uppercase
		"1-counter",      // leading digit
		"-counter",       // leading hyphen
		"fw counter",     // whitespace
		"font-face",      // reserved
		"annotation-xml", // reserved
		"color-profile",  // reserved
		"missing-glyph",  // reserved
		"font-face-src",  // reserved
		"fw/counter",     // slash
	}
	for _, tag := range invalid {
		if err := ValidateCustomElementTag(tag); err == nil {
			t.Errorf("expected %q to be rejected, got nil", tag)
		}
	}
}

func TestGenerateAndWriteElementExport(t *testing.T) {
	opts := ElementExportOptions{
		TagName:       "fw-counter",
		WasmURL:       "/_fw/fw-counter.wasm",
		WasmSRI:       "sha384-abc123",
		ObservedAttrs: []string{"initial-count", "label", "LABEL"},
		ShadowDOM:     true,
	}

	js, err := GenerateElementWrapperJS(opts)
	if err != nil {
		t.Fatalf("GenerateElementWrapperJS failed: %v", err)
	}
	for _, want := range []string{
		`const TAG_NAME = "fw-counter";`,
		`const WASM_URL = "/_fw/fw-counter.wasm";`,
		`const WASM_SRI = "sha384-abc123";`,
		`const OBSERVED_ATTRS = Object.freeze(["initial-count","label"]);`,
		`const USE_SHADOW_DOM = true;`,
		`export class FwCounterElement extends HTMLElement`,
		`static get observedAttributes()`,
		`connectedCallback()`,
		`attributeChangedCallback(name, oldValue, newValue)`,
		`disconnectedCallback()`,
		`attachShadow({ mode: "open" })`,
		`customElements.define(TAG_NAME, FwCounterElement);`,
		`loadWasmOnce()`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("wrapper JS missing %q", want)
		}
	}
	if strings.Contains(js, "eval(") || strings.Contains(js, "new Function") || strings.Contains(js, "innerHTML") {
		t.Errorf("wrapper JS violates strict CSP")
	}

	dts := GenerateElementDTS(opts)
	for _, want := range []string{
		`export interface FwCounterElementProps`,
		`"initial-count"?: string;`,
		`"label"?: string;`,
		`export declare class FwCounterElement extends HTMLElement`,
		`interface HTMLElementTagNameMap`,
		`"fw-counter": FwCounterElement;`,
		`namespace JSX`,
		`interface IntrinsicElements`,
	} {
		if !strings.Contains(dts, want) {
			t.Errorf("DTS missing %q", want)
		}
	}

	outDir := t.TempDir()
	files, err := WriteElementExport(outDir, opts)
	if err != nil {
		t.Fatalf("WriteElementExport failed: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("got %d files, want 2", len(files))
	}
	if filepath.Base(files[0]) != "fw-counter.js" || filepath.Base(files[1]) != "fw-counter.d.ts" {
		t.Fatalf("unexpected exported file names: %v", files)
	}
	for _, f := range files {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("stat %s: %v", f, err)
		}
	}

	// Verify syntax via node --check when available.
	if nodePath, err := exec.LookPath("node"); err == nil {
		mjsPath := filepath.Join(outDir, "fw-counter.mjs")
		if err := os.WriteFile(mjsPath, []byte(js), 0o644); err != nil {
			t.Fatalf("write mjs: %v", err)
		}
		cmd := exec.Command(nodePath, "--check", mjsPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("node --check failed: %v\n%s", err, string(out))
		}
	}

	// Unsafe URL rejection.
	badOpts := opts
	badOpts.WasmURL = "javascript:alert(1)"
	if _, err := GenerateElementWrapperJS(badOpts); err == nil {
		t.Fatalf("expected javascript: URL to be rejected")
	}
}
