package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/config"
)

func TestScaffoldExperimentalSetsGo127AndBuildTag(t *testing.T) {
	testCases := []struct {
		name         string
		template     string
		experimental bool
		wantGo       string
		wantExp      bool
	}{
		{name: "default stable", template: TemplateDefault, wantGo: "go 1.25.0"},
		{name: "default experimental", template: TemplateDefault, experimental: true, wantGo: "go 1.27.0", wantExp: true},
		{name: "local-first experimental", template: TemplateLocalFirst, experimental: true, wantGo: "go 1.27.0", wantExp: true},
		{name: "crud experimental", template: TemplateCRUD, experimental: true, wantGo: "go 1.27.0", wantExp: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := ScaffoldProjectWithOptions(t.TempDir(), "exp-app", ScaffoldOptions{Template: tc.template, Experimental: tc.experimental})
			if err != nil {
				t.Fatalf("ScaffoldProjectWithOptions() error = %v", err)
			}
			gomod, err := os.ReadFile(filepath.Join(res.ProjectDir, "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(gomod), "\n"+tc.wantGo+"\n") {
				t.Fatalf("go.mod = %q, want go directive %q", gomod, tc.wantGo)
			}
			cfg, err := config.Load(filepath.Join(res.ProjectDir, "fw.json"))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Build.Experimental != tc.wantExp {
				t.Fatalf("Build.Experimental = %v, want %v", cfg.Build.Experimental, tc.wantExp)
			}
		})
	}
}

func TestPinnedFrameworkVersion(t *testing.T) {
	testCases := []struct {
		name    string
		version string
		want    bool
	}{
		{name: "tagged module version", version: "v1.6.1", want: true},
		{name: "source-tree build", version: "(devel)", want: false},
		{name: "empty", version: "", want: false},
		{name: "dirty checkout stamp", version: "v1.19.1-0.20261221120000-abcdef123456+dirty", want: false},
		{name: "pseudo-version of an untagged commit", version: "v1.19.1-0.20261221120000-abcdef123456", want: false},
		{name: "pseudo-version after a prerelease tag", version: "v1.20.0-rc.1.0.20261221120000-abcdef123456", want: false},
		{name: "tagged prerelease", version: "v1.20.0-rc.1", want: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isReleaseVersion(tc.version); got != tc.want {
				t.Fatalf("isReleaseVersion(%q) = %v, want %v", tc.version, got, tc.want)
			}
		})
	}
	if v := PinnedFrameworkVersion(); !strings.HasPrefix(v, "v") {
		t.Fatalf("PinnedFrameworkVersion() = %q, want a v-prefixed module version", v)
	}
}
