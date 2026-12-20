package main

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

// TestParseExportFlagsBase checks that --base reaches ExportOptions.BasePath in
// both the separate-value and equals forms.
func TestParseExportFlagsBase(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "separate value", args: []string{"--out", "out", "--target", "github-pages", "--base", "/repo/"}, want: "/repo/"},
		{name: "equals form", args: []string{"--out=out", "--target=github-pages", "--base=/repo/"}, want: "/repo/"},
		{name: "absent", args: []string{"--out", "out", "--target", "github-pages"}, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts, ok := parseExportFlags(tc.args, t.TempDir(), config.Default())
			if !ok {
				t.Fatalf("parseExportFlags(%q) ok = false, want true", tc.args)
			}
			if opts.BasePath != tc.want {
				t.Errorf("got BasePath %q, want %q", opts.BasePath, tc.want)
			}
		})
	}
}
