package tools

import (
	"testing"
)

func TestVetCSPWildcardSources(t *testing.T) {
	t.Run("bare_scheme_and_star_are_reported", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "server/csp.go", `package server

import "github.com/monstercameron/GoWebFrameWerks/app"

var policy = app.CSPSources{
	Img:   []string{"https:", "data:"},
	Frame: []string{"*"},
	Media: []string{"https://media.example.com"},
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, d := range res.Diagnostics {
			if d.Code == "FW-VET-CSP-WILDCARD" {
				got = append(got, d.Message)
			}
		}
		if len(got) != 3 {
			t.Fatalf("got %d wildcard warnings %q, want 3 (https:, data:, *)", len(got), got)
		}
	})

	t.Run("named_hosts_and_non_scheme_text_are_clean", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "server/csp_ok.go", `package server

import "github.com/monstercameron/GoWebFrameWerks/app"

var policy = app.CSPSources{
	Img:    []string{"'self'", "https://cdn.example.com", "blob:https://x.example"},
	Script: []string{"'nonce-abc'", "'wasm-unsafe-eval'"},
	Frame:  []string{"https://player.vimeo.com/video/1"},
}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range res.Diagnostics {
			if d.Code == "FW-VET-CSP-WILDCARD" {
				t.Fatalf("false positive: %s", d.Message)
			}
		}
	})

	t.Run("other_packages_with_the_same_type_name_are_clean", func(t *testing.T) {
		dir := t.TempDir()
		writeTempGoFile(t, dir, "server/local.go", `package server

type CSPSources struct{ Img []string }

var local = CSPSources{Img: []string{"https:"}}
`)
		res, err := RunVet(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range res.Diagnostics {
			if d.Code == "FW-VET-CSP-WILDCARD" {
				t.Fatalf("flagged a type that is not app.CSPSources: %s", d.Message)
			}
		}
	})
}

func TestIsWildcardCSPSource(t *testing.T) {
	tests := []struct {
		src  string
		want bool
	}{
		{"*", true},
		{"https:", true},
		{"data:", true},
		{"blob:", true},
		{"wss:", true},
		{"chrome-extension:", true},
		{"https://cdn.example.com", false},
		{"'self'", false},
		{"'nonce-abc'", false},
		{"blob:https://x.example", false},
		{":", false},
		{"1http:", false},
		{"", false},
	}
	for _, tc := range tests {
		if got := isWildcardCSPSource(tc.src); got != tc.want {
			t.Errorf("isWildcardCSPSource(%q) = %v, want %v", tc.src, got, tc.want)
		}
	}
}
