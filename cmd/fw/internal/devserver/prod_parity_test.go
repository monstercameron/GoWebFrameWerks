package devserver

import (
	"reflect"
	"strings"
	"testing"
)

func TestResolveDevBuildTags(t *testing.T) {
	tests := []struct {
		name string
		cfg  DevParityConfig
		want []string
	}{
		{
			name: "default without prod parity",
			cfg:  DevParityConfig{ProdParity: false},
			want: []string{"fwdev"},
		},
		{
			name: "prod parity enabled",
			cfg:  DevParityConfig{ProdParity: true},
			want: []string{"production", "fwdev"},
		},
		{
			name: "prod parity merges deduplicates and sorts extras",
			cfg: DevParityConfig{
				ProdParity:     true,
				ExtraBuildTags: []string{"  sqlite ", "fwdev", "custom", "", "production", "analytics", "custom"},
			},
			want: []string{"production", "fwdev", "analytics", "custom", "sqlite"},
		},
		{
			name: "no prod parity merges deduplicates and sorts extras",
			cfg: DevParityConfig{
				ProdParity:     false,
				ExtraBuildTags: []string{"zeta", "fwdev", "alpha", "  "},
			},
			want: []string{"fwdev", "alpha", "zeta"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveDevBuildTags(tc.cfg)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ResolveDevBuildTags(%+v) = %v, want %v", tc.cfg, got, tc.want)
			}
		})
	}
}

func TestVerifyCSSParityIdentical(t *testing.T) {
	devCSS := `
	/* dev comment */
	:root {
		--brand: #2563eb;
		--gap:   12px;
	}
	.card ,  .panel {
		padding: 1rem;
		color: #111;
	}
	@media (min-width: 768px) {
		.card {
			padding: 2rem;
		}
	}
	`
	prodCSS := `:root{--gap:12px;--brand:#2563eb}.card,.panel{color:#111;padding:1rem}@media (min-width: 768px){.card{padding:2rem}}`

	diffs := VerifyCSSParity(devCSS, prodCSS)
	if len(diffs) != 0 {
		t.Fatalf("expected no parity diffs, got: %v", diffs)
	}
}

func TestVerifyCSSParityDetectsDriftAndMissing(t *testing.T) {
	devCSS := `
	:root {
		--brand: #2563eb;
		--dev-only: 1px;
	}
	.btn {
		padding: 4px;
		border-radius: 6px;
	}
	.dev-extra {
		display: block;
	}
	`
	prodCSS := `
	:root {
		--brand: #1d4ed8;
		--prod-only: 2px;
	}
	.btn {
		padding: 8px;
		border-radius: 6px;
	}
	.prod-only {
		margin: 0;
	}
	`

	diffs := VerifyCSSParity(devCSS, prodCSS)
	joined := strings.Join(diffs, "\n")

	expected := []string{
		"drifted custom property: :root {--brand} dev=#2563eb prod=#1d4ed8",
		"missing custom property in prod: :root {--dev-only}",
		"missing custom property in dev: :root {--prod-only}",
		"drifted declaration: .btn {padding} dev=4px prod=8px",
		"missing selector in prod: .dev-extra",
		"missing selector in dev: .prod-only",
	}
	for _, want := range expected {
		if !strings.Contains(joined, want) {
			t.Errorf("expected diff containing %q, got:\n%s", want, joined)
		}
	}
	if len(diffs) != len(expected) {
		t.Fatalf("expected %d diffs, got %d:\n%s", len(expected), len(diffs), joined)
	}
}

func TestVerifyCSSParityNestedAtRulesAndStrings(t *testing.T) {
	devCSS := `@media (prefers-color-scheme: dark) { .hero::before { content: "/* not a comment */; }"; color: white; } }`
	prodCSS := `@media (prefers-color-scheme: dark) { .hero::before { content: "/* not a comment */; }"; color: black; } }`

	diffs := VerifyCSSParity(devCSS, prodCSS)
	if len(diffs) != 1 || !strings.Contains(diffs[0], "drifted declaration: @media (prefers-color-scheme: dark) > .hero::before {color}") {
		t.Fatalf("unexpected diffs: %v", diffs)
	}
}

func TestVerifyCSSParityIgnoresTopLevelAtStatements(t *testing.T) {
	devCSS := `@charset "UTF-8"; @import "reset.css"; .a { color: red; }`
	prodCSS := `.a { color: red; }`

	if diffs := VerifyCSSParity(devCSS, prodCSS); len(diffs) != 0 {
		t.Fatalf("expected empty diffs, got %v", diffs)
	}
}
