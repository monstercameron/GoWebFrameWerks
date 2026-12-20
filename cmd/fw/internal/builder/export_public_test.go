package builder

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func exportPublicFixture(t *testing.T, target string, files map[string]string) (ExportResult, string, string, error) {
	t.Helper()
	public := t.TempDir()
	for name, body := range files {
		writeIssue58File(t, filepath.Join(public, filepath.FromSlash(name)), body)
	}
	cfg := config.Default()
	cfg.Features.SSRMode = "csr"
	out := t.TempDir()
	res, err := Export(ExportOptions{PublicDir: public, OutDir: out, Target: target, Config: cfg})
	return res, out, public, err
}

func TestExportEmitsPerFileCacheRules(t *testing.T) {
	files := map[string]string{
		"base.css":          "a{}",
		"fonts/inter.woff2": "w",
		"fonts/x/y.woff2":   "w",
	}
	tests := []struct {
		target string
		file   string
		want   []string
		absent []string
	}{
		{"cloudflare", "_headers", []string{
			"\n/index.html\n  Cache-Control: no-cache\n",
			"\n/\n  Cache-Control: no-cache\n",
			"\n/base.css\n  Cache-Control: " + exportPublicCacheControl + "\n",
			"\n/fonts/*\n  Cache-Control: " + exportPublicCacheControl + "\n",
			"/_fw/assets/*.js\n  Content-Type: application/javascript; charset=utf-8\n  Cache-Control: public, max-age=31536000, immutable",
		}, []string{"/fonts/x/"}},
		{"netlify", "_headers", []string{"/base.css", "/fonts/*"}, nil},
		{"nginx", "nginx.conf", []string{
			`location = /index.html {`, `location = /base.css {`, `location ^~ /fonts/ {`,
			`add_header Cache-Control "` + exportPublicCacheControl + `";`,
			`add_header Cache-Control "public, max-age=31536000, immutable";`,
		}, nil},
		{"caddy", "Caddyfile", []string{
			"@entry path / /index.html", `header @entry Cache-Control "no-cache"`,
			"@public path /base.css /fonts/*", `header @public Cache-Control "` + exportPublicCacheControl + `"`,
			`header @assets Cache-Control "public, max-age=31536000, immutable"`,
		}, nil},
		{"vercel", "vercel.json", []string{
			`"source": "/index.html"`, `"source": "/base.css"`, `"source": "/fonts/(.*)"`,
			`"value": "no-cache"`,
		}, nil},
		{"s3", "upload-plan.json", []string{`"cacheControlPublic": "` + exportPublicCacheControl + `"`, `"cacheControlEntry": "no-cache"`}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.target, func(t *testing.T) {
			_, out, _, err := exportPublicFixture(t, tc.target, files)
			if err != nil {
				t.Fatalf("Export() err = %v", err)
			}
			got, err := os.ReadFile(filepath.Join(out, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tc.want {
				if !strings.Contains(string(got), w) {
					t.Errorf("%s missing %q:\n%s", tc.file, w, got)
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(string(got), a) {
					t.Errorf("%s contains %q:\n%s", tc.file, a, got)
				}
			}
		})
	}
}

func TestExportVercelJSONStaysValid(t *testing.T) {
	_, out, _, err := exportPublicFixture(t, "vercel", map[string]string{"a.css": "x", "d/b.css": "y"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(out, "vercel.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Headers []struct {
			Source string `json:"source"`
		} `json:"headers"`
	}
	if err := jsonUnmarshalForTest(raw, &doc); err != nil {
		t.Fatalf("vercel.json: %v\n%s", err, raw)
	}
	if got, want := len(doc.Headers), 5; got != want {
		t.Errorf("headers entries = %d, want %d", got, want)
	}
}

func TestExportKeepsPublicHostConfig(t *testing.T) {
	tests := []struct {
		target string
		name   string
	}{
		{"cloudflare", "_headers"},
		{"netlify", "_headers"},
		{"vercel", "vercel.json"},
		{"nginx", "nginx.conf"},
		{"caddy", "Caddyfile"},
	}
	for _, tc := range tests {
		t.Run(tc.target, func(t *testing.T) {
			res, out, _, err := exportPublicFixture(t, tc.target, map[string]string{tc.name: "USER-OWNED", "a.css": "x"})
			if err != nil {
				t.Fatalf("Export() err = %v", err)
			}
			got, err := os.ReadFile(filepath.Join(out, tc.name))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != "USER-OWNED" {
				t.Errorf("%s = %q, want the public file untouched", tc.name, got)
			}
			if !containsSubstring(res.Warnings, "public "+tc.name+" is used as is") {
				t.Errorf("warnings %v, want a note about skipped generated %s", res.Warnings, tc.name)
			}
			count := 0
			for _, f := range res.Files {
				if f == tc.name {
					count++
				}
			}
			if count != 1 {
				t.Errorf("%s listed %d times in Files %v, want 1", tc.name, count, res.Files)
			}
		})
	}
}

func TestExportPublicRedirectsPreserved(t *testing.T) {
	_, out, _, err := exportPublicFixture(t, "netlify", map[string]string{"_redirects": "/a /b 301"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(out, "_redirects"))
	if err != nil || string(got) != "/a /b 301" {
		t.Errorf("_redirects = %q, %v, want preserved", got, err)
	}
}

func TestExportRejectsGeneratedFileCollision(t *testing.T) {
	tests := []struct {
		name   string
		target string
		file   string
	}{
		{"github 404", "github-pages", "404.html"},
		{"s3 upload plan", "s3", "upload-plan.json"},
		{"edge middleware", "cloudflare", "functions/_middleware.js"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			public := t.TempDir()
			writeIssue58File(t, filepath.Join(public, filepath.FromSlash(tc.file)), "mine")
			cfg := config.Default()
			cfg.Features.SSRMode = "csr"
			out := t.TempDir()
			_, err := Export(ExportOptions{PublicDir: public, OutDir: out, Target: tc.target, PrecompressedEdge: true, Config: cfg})
			if err == nil {
				t.Fatal("Export() err = nil, want collision error")
			}
			msg := err.Error()
			for _, want := range []string{"FW-EXPORT-COLLISION", filepath.Join(public, filepath.FromSlash(tc.file)), filepath.Join(out, filepath.FromSlash(tc.file))} {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q missing %q", msg, want)
				}
			}
		})
	}
}

func TestPublicCacheRulesSkipsUnsafeNames(t *testing.T) {
	rules, skipped := publicCacheRules([]string{"ok.css", "a b.css", "d/x", "d/y", "we(ird)/z"})
	if got, want := len(rules), 2; got != want {
		t.Errorf("rules = %v, want %d entries", rules, want)
	}
	if len(skipped) != 2 {
		t.Errorf("skipped = %v, want 2 entries", skipped)
	}
}

func jsonUnmarshalForTest(raw []byte, v any) error { return json.Unmarshal(raw, v) }
