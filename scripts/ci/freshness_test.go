//go:build !js || !wasm

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestFrameworkVersions(t *testing.T) {
	tests := []struct {
		name string
		line string
		want []string
	}{
		{"v-prefixed patch", "Try the v1.3.0 studio", []string{"v1.3.0"}},
		{"v-prefixed minor", "added in v1.3", []string{"v1.3"}},
		{"bare patch", "recorded with the 1.3.0 build", []string{"1.3.0"}},
		{"module at version", "go get github.com/monstercameron/GoWebFrameWerks@v1.2.1", []string{"v1.2.1"}},
		{"pre-1.0 line", "targets v0.2.0", []string{"v0.2.0"}},
		{"two mentions", "from v1.0.0 to v1.1.0", []string{"v1.0.0", "v1.1.0"}},
		{"decimal is not a version", "1.5× faster, 1.2 MB, 0.85x", nil},
		{"bare minor is not a version", "the 1.3 studio", nil},
		{"go toolchain", "needs Go 1.25.0 or go 1.24.1", nil},
		{"go prefix", "GOTOOLCHAIN=go1.25.0 and tinygo 0.31.2", nil},
		{"react", "React 19.2.4 with React.memo", nil},
		{"node and browsers", "Node 22.1.0, Chromium 131.0.1, wasm-opt 119.0.0", nil},
		{"other module", "go get golang.org/x/tools@v0.28.0", nil},
		{"url path", "see https://example.com/docs/1.2.3/page and /v1.2.3/x", nil},
		{"ip address", "listen on 127.0.0.1:8080", nil},
		{"four part number", "build 1.2.3.4", nil},
		{"identifier", "api_v1.2.3 and foo1.2.3", nil},
		{"major two", "the v2.0.0 plan and 2.1.0", nil},
		{"huge number", "RFC 9110 section 15.3.1 and 19.2.4", nil},
		{"http", "HTTP/1.1 and HTTP 1.1.1", nil},
		{"quoted other product", "`Go 1.25.0` and (React 18.0.0)", nil},
		{"quoted ours", "`v1.4.0` shipped", []string{"v1.4.0"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, m := range frameworkVersions(tc.line) {
				got = append(got, m.token)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("frameworkVersions(%q) = %v, want %v", tc.line, got, tc.want)
			}
		})
	}
}

func TestScanFreshness(t *testing.T) {
	tests := []struct {
		name    string
		rel     string
		content string
		want    []int // line numbers that must fail
	}{
		{"current line passes", "docs/a.md", "v1.7.0 and v1.7 and 1.7.3\n", nil},
		{"newer line passes", "docs/a.md", "coming in v1.9.0\n", nil},
		{"old line fails", "docs/a.md", "ok\nTry v1.3.0\nok\n", []int{2}},
		{"old major fails", "docs/a.md", "v0.9.0\n", []int{1}},
		{"same line twice reported once", "docs/a.md", "v1.3.0 then v1.3.0\n", []int{1}},
		{"markdown marker on the line", "docs/a.md", "Added in v1.3.0 <!-- fw:history -->\nTry v1.3.0\n", []int{2}},
		{"go comment marker", "site/x.go", "// fw:history\nvar a = \"v1.3.0\" // fw:history\nvar b = \"v1.3.0\"\n", []int{3}},
		{"css marker", "site/static/a.css", "/* v1.3.0 fw:history */\n/* v1.3.0 */\n", []int{2}},
		{
			"heading marker covers its section",
			"docs/a.md",
			"# Doc\n\n## Version history <!-- fw:history -->\nv1.0.0\n### Sub\nv1.1.0\n## Next\nv1.2.0\n",
			[]int{8},
		},
		{
			"heading marker ends at a higher heading",
			"docs/a.md",
			"## A\n### Old <!-- fw:history -->\nv1.0.0\n## B\nv1.1.0\n",
			[]int{5},
		},
		{
			"marked heading itself may name the old version",
			"docs/a.md",
			"## Renamed in v1.6.0 <!-- fw:history -->\nv1.6.0 renamed it\n",
			nil,
		},
		{"marker on a non-heading line has no section effect", "docs/a.md", "text <!-- fw:history -->\nv1.0.0\n", []int{2}},
		{"hash inside a code fence is not a heading", "docs/a.md", "## H <!-- fw:history -->\n```\n# comment\n```\nv1.0.0\n", nil},
		{"CRLF", "docs/a.md", "ok\r\nv1.3.0\r\n", []int{2}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := scanFreshness(tc.rel, tc.content, 1, 7)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d failures %q, want lines %v", len(got), got, tc.want)
			}
			for i, line := range tc.want {
				prefix := tc.rel + ":" + string(rune('0'+line)) + " "
				if !strings.HasPrefix(got[i], prefix) {
					t.Errorf("failure %d = %q, want prefix %q", i, got[i], prefix)
				}
			}
		})
	}

	t.Run("message names the version, the line and the remedy", func(t *testing.T) {
		got := scanFreshness("README.md", "Try v1.3.0\n", 1, 7)
		if len(got) != 1 {
			t.Fatalf("got %q, want one failure", got)
		}
		for _, want := range []string{"README.md:1", "v1.3.0", "1.7", "update it", "fw:history"} {
			if !strings.Contains(got[0], want) {
				t.Errorf("message %q does not contain %q", got[0], want)
			}
		}
	})

	t.Run("benchBuild declaration is not a mention", func(t *testing.T) {
		if got := scanFreshness("site/bench_data.go", "const benchBuild = \"1.6.29\"\n", 1, 7); len(got) != 0 {
			t.Errorf("got %q, want none", got)
		}
	})
}

func TestFreshnessFile(t *testing.T) {
	tests := []struct {
		rel  string
		want bool
	}{
		{"README.md", true},
		{"llms.txt", true},
		{"docs/01-getting-started.md", true},
		{"docs/rfcs/0001.md", true},
		{"docs/api-changelog.json", false},
		{"docs/api-changelog.md", false},
		{"docs/MIGRATING_FROM_GOWEBCOMPONENTS.md", false},
		{"docs/migration-guide.md", false},
		{"docs/release-notes-1.2.md", false},
		{"CHANGELOG.md", false},
		{"notes/DEVLOG.md", false},
		{"examples/14-islands-auto-derived/README.md", true},
		{"examples/14-islands-auto-derived/main.go", false},
		{"site/page_home.go", true},
		{"site/site_test.go", false},
		{"site/testdata/a.go", false},
		{"site/static/index.html", true},
		{"site/static/scale/boot.js", true},
		{"site/static/boot.css", true},
		{"site/static/wasm_exec.js", false},
		{"site/static/scale/wasm_exec.js", false},
		{"site/static/assets/logo.png", false},
		{"docs/testdata/x.md", false},
		{"rx/signal.go", false},
		{"spec.md", false},
	}
	for _, tc := range tests {
		t.Run(tc.rel, func(t *testing.T) {
			if got := freshnessFile(tc.rel); got != tc.want {
				t.Errorf("freshnessFile(%q) = %v, want %v", tc.rel, got, tc.want)
			}
		})
	}
}

func TestCheckBenchProvenance(t *testing.T) {
	tests := []struct {
		name    string
		source  string // contents of site/bench_data.go; empty means the file is missing
		major   int
		minor   int
		wantErr string
	}{
		{"current line", "const benchBuild = \"1.7.0\"\n", 1, 7, ""},
		{"previous minor", "const benchBuild = \"1.6.29\"\n", 1, 7, ""},
		{"two minors old", "const benchBuild = \"1.5.9\"\n", 1, 7, "re-record"},
		{"previous major", "const benchBuild = \"0.9.0\"\n", 1, 7, "re-record"},
		{"in a const block", "const (\n\tbenchBuild = \"1.6.0\"\n)\n", 1, 7, ""},
		{"x.0 accepts the previous major", "const benchBuild = \"1.9.4\"\n", 2, 0, ""},
		{"x.0 rejects two majors back", "const benchBuild = \"0.9.4\"\n", 2, 0, "re-record"},
		{"missing constant", "package main\n", 1, 7, "benchBuild not found"},
		{"missing file", "", 1, 7, "read failed"},
		{"malformed build", "const benchBuild = \"latest\"\n", 1, 7, "benchBuild"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.source != "" {
				writeTestFile(t, filepath.Join(dir, "site", "bench_data.go"), tc.source)
			}
			got := checkBenchProvenance(dir, tc.major, tc.minor)
			if tc.wantErr == "" {
				if len(got) != 0 {
					t.Fatalf("got %q, want none", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], tc.wantErr) {
				t.Fatalf("got %q, want one failure containing %q", got, tc.wantErr)
			}
		})
	}
}

func TestCheckFreshnessWalk(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "site", "bench_data.go"), "const benchBuild = \"1.6.2\"\n")
	writeTestFile(t, filepath.Join(dir, "README.md"), "Current v1.7.0\n")
	writeTestFile(t, filepath.Join(dir, "docs", "guide.md"), "stale v1.3.0\n")
	writeTestFile(t, filepath.Join(dir, "docs", "MIGRATING.md"), "from v0.1.0\n")
	writeTestFile(t, filepath.Join(dir, "CHANGELOG.md"), "v0.1.0\n")
	writeTestFile(t, filepath.Join(dir, "docs", "testdata", "x.md"), "v0.1.0\n")
	writeTestFile(t, filepath.Join(dir, "site", "page.go"), "var s = \"Try the 1.3.0 studio\" // fw:history\n")

	got, scanned := checkFreshness(dir, "1.7.0")
	if scanned != 4 {
		t.Errorf("scanned %d files, want 4 (README.md, docs/guide.md, site/page.go, site/bench_data.go)", scanned)
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], "docs/guide.md:1 ") {
		t.Fatalf("got %q, want one failure at docs/guide.md:1", got)
	}
}

func TestParseLine(t *testing.T) {
	for _, bad := range []string{"nonsense", "1", "a.b", "1.x"} {
		if _, _, err := parseLine(bad); err == nil {
			t.Errorf("parseLine(%q) accepted a non-version", bad)
		}
	}
	if major, minor, err := parseLine("1.7.0-rc.1"); err != nil || major != 1 || minor != 7 {
		t.Errorf("parseLine(1.7.0-rc.1) = %d, %d, %v, want 1, 7, nil", major, minor, err)
	}
}

func TestRunFreshnessTo(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "VERSION"), "1.7.0\n")
	writeTestFile(t, filepath.Join(dir, "site", "bench_data.go"), "const benchBuild = \"1.6.2\"\n")
	writeTestFile(t, filepath.Join(dir, "README.md"), "Stale v1.3.0\n")

	var out bytes.Buffer
	if err := runFreshnessTo([]string{"--root", dir}, &out); err == nil || !strings.Contains(out.String(), "README.md:1") {
		t.Fatalf("stale README: err=%v out=%q, want failure naming README.md:1", err, out.String())
	}

	writeTestFile(t, filepath.Join(dir, "README.md"), "Stale v1.3.0 <!-- fw:history -->\n")
	out.Reset()
	if err := runFreshnessTo([]string{"--root", dir}, &out); err != nil {
		t.Fatalf("marked README: %v\n%s", err, out.String())
	}

	out.Reset()
	if err := runFreshnessTo([]string{"--root", dir, "--version", "1.9.0"}, &out); err == nil || !strings.Contains(out.String(), "re-record") {
		t.Fatalf("--version 1.9.0: err=%v out=%q, want benchmark failure", err, out.String())
	}
}
