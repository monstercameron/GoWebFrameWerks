package main

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

func TestParseBrowserArgs(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		want    browserArgs
		wantErr bool
	}{
		{name: "no action", args: nil, wantErr: true},
		{name: "unknown action", args: []string{"kill"}, wantErr: true},
		{name: "list", args: []string{"list"}, want: browserArgs{action: "list"}},
		{name: "list with extra", args: []string{"list", "x"}, wantErr: true},
		{name: "close", args: []string{"close", "s1"}, want: browserArgs{action: "close", sessionID: "s1"}},
		{name: "close without id", args: []string{"close"}, wantErr: true},
		{name: "close with flag", args: []string{"close", "--all"}, wantErr: true},
		{name: "open bare", args: []string{"open"}, want: browserArgs{action: "open"}},
		{
			name: "open all flags",
			args: []string{"open", "--url", "/about", "--viewport=390x844", "--locale", "de-DE", "--color-scheme=dark", "--reduced-motion", "--timeout", "5s"},
			want: browserArgs{action: "open", open: mcpserver.BrowserOpenRequest{
				URL: "/about", Viewport: &mcpserver.BrowserViewport{Width: 390, Height: 844},
				Locale: "de-DE", ColorScheme: "dark", ReducedMotion: true, TimeoutMs: 5000,
			}},
		},
		{name: "open missing value", args: []string{"open", "--url"}, wantErr: true},
		{name: "open value is flag", args: []string{"open", "--url", "--reduced-motion"}, wantErr: true},
		{name: "open empty equals", args: []string{"open", "--locale="}, wantErr: true},
		{name: "open bad viewport", args: []string{"open", "--viewport", "wide"}, wantErr: true},
		{name: "open zero viewport", args: []string{"open", "--viewport", "0x10"}, wantErr: true},
		{name: "open bad scheme", args: []string{"open", "--color-scheme", "sepia"}, wantErr: true},
		{name: "open bad timeout", args: []string{"open", "--timeout", "soon"}, wantErr: true},
		{name: "open unknown flag", args: []string{"open", "--bogus"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, msg := parseBrowserArgs(tc.args)
			if (msg != "") != tc.wantErr {
				t.Fatalf("parseBrowserArgs(%q) message = %q, want error %v", tc.args, msg, tc.wantErr)
			}
			if !tc.wantErr && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseBrowserArgs(%q) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}
}

func TestDevBrowserFlag(t *testing.T) {
	got, msg := parseDevFlags([]string{"--browser", "--prod-parity"})
	if msg != "" || !got.browser || !got.prodParity {
		t.Fatalf("parseDevFlags(--browser --prod-parity) = %+v, %q, want browser and prodParity set", got, msg)
	}
}

func TestBrowserCommandUsageAndOffline(t *testing.T) {
	t.Chdir(t.TempDir())
	cases := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{name: "usage", args: []string{"--json", "browser"}, wantExit: exitUsageOrConfig},
		{name: "no dev server", args: []string{"--json", "browser", "list"}, wantExit: exitFailure},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), tc.args, &stdout, &stderr)
			if code != tc.wantExit {
				t.Fatalf("fw %v exit = %d, want %d (stdout %s)", tc.args, code, tc.wantExit, stdout.String())
			}
			var env struct {
				OK          bool `json:"ok"`
				Diagnostics []struct {
					Code string `json:"code"`
				} `json:"diagnostics"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
				t.Fatalf("decode envelope %q: %v", stdout.String(), err)
			}
			if env.OK || len(env.Diagnostics) == 0 {
				t.Fatalf("envelope = %+v, want a failure with a diagnostic", env)
			}
		})
	}
}
