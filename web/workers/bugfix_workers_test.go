//go:build !js || !wasm

package workers

import (
	"context"
	"errors"
	"testing"
)

func TestBugfixValidateScriptURLBrowserNormalization(t *testing.T) {
	cases := []struct {
		name    string
		url     string
		wantErr error
	}{
		{name: "valid_relative", url: "/worker.js", wantErr: nil},
		{name: "valid_https", url: "https://example.com/worker.js", wantErr: nil},
		{name: "valid_blob", url: "blob:https://example.com/uuid-1", wantErr: nil},
		{name: "valid_relative_colon_path", url: "/a/b:c.js", wantErr: nil},
		{name: "valid_relative_space_path", url: "my folder/worker.js", wantErr: nil},
		{name: "valid_long_scheme_no_panic", url: "customlongscheme12345://example.com/w.js", wantErr: nil},
		{name: "empty", url: "", wantErr: ErrInvalidURL},
		{name: "whitespace_only", url: "  \t\r\n ", wantErr: ErrInvalidURL},
		{name: "empty_scheme", url: ":worker.js", wantErr: ErrInvalidURL},
		{name: "leading_space_javascript", url: " javascript:alert(1)", wantErr: ErrInvalidURL},
		{name: "leading_tab_javascript", url: "\tjavascript:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_tab_javascript", url: "java\tscript:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_lf_javascript", url: "java\nscript:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_cr_data", url: "da\rta:text/javascript,1", wantErr: ErrInvalidURL},
		{name: "leading_c0_vbscript", url: "\x01vbscript:msgbox(1)", wantErr: ErrInvalidURL},
		{name: "mixed_whitespace_c0_case", url: " \x00\tDa\r\n\tTa:text/javascript,1", wantErr: ErrInvalidURL},
		{name: "embedded_nul_in_scheme", url: "java\x00script:alert(1)", wantErr: ErrInvalidURL},
		{name: "embedded_space_in_scheme", url: "java script:alert(1)", wantErr: ErrInvalidURL},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateScriptURL(tc.url); !errors.Is(err, tc.wantErr) {
				t.Errorf("validateScriptURL(%q): got %v, want %v", tc.url, err, tc.wantErr)
			}
			w, err := Spawn(ctx, tc.url, Options{})
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Spawn(%q): got %v, want %v", tc.url, err, tc.wantErr)
			}
			if w != nil {
				w.Terminate()
			}
			sw, err := SpawnShared(ctx, tc.url, "test")
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("SpawnShared(%q): got %v, want %v", tc.url, err, tc.wantErr)
			}
			if sw != nil {
				sw.Close()
			}
		})
	}
}
