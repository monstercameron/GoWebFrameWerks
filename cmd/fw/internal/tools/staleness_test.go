package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeStaleFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStaleCLIWarning(t *testing.T) {
	req := func(v string) string {
		return "module example.com/app\n\ngo 1.25.0\n\nrequire " + fwModulePath + " " + v + "\n"
	}
	tests := []struct {
		name  string
		files map[string]string
		cli   string
		want  bool
	}{
		{"newer minor", map[string]string{"go.mod": req("v1.14.0")}, "v1.13.1", true},
		{"newer major", map[string]string{"go.mod": req("v2.0.0")}, "v1.13.1", true},
		{"newer patch only", map[string]string{"go.mod": req("v1.13.9")}, "v1.13.1", false},
		{"equal", map[string]string{"go.mod": req("v1.13.1")}, "v1.13.1", false},
		{"older project", map[string]string{"go.mod": req("v1.2.0")}, "v1.13.1", false},
		{"devel cli", map[string]string{"go.mod": req("v1.14.0")}, "devel", false},
		{"empty cli", map[string]string{"go.mod": req("v1.14.0")}, "", false},
		{"pseudo version project", map[string]string{"go.mod": req("v1.14.0-0.20240101000000-abcdef123456")}, "v1.13.1", true},
		{"no framework require", map[string]string{"go.mod": "module example.com/app\n\ngo 1.25.0\n"}, "v1.13.1", false},
		{"no go.mod", map[string]string{}, "v1.13.1", false},
		{"local replace", map[string]string{"go.mod": req("v1.14.0") + "replace " + fwModulePath + " => ../fw\n"}, "v1.13.1", false},
		{"local replace block", map[string]string{"go.mod": req("v1.14.0") + "replace (\n\t" + fwModulePath + " v1.14.0 => ./vendor/fw\n)\n"}, "v1.13.1", false},
		{"versioned replace still warns", map[string]string{"go.mod": req("v1.14.0") + "replace " + fwModulePath + " => example.com/fork v1.14.1\n"}, "v1.13.1", true},
		{"go.work replace", map[string]string{"go.mod": req("v1.14.0"), "go.work": "go 1.25.0\n\nuse .\n\nreplace " + fwModulePath + " => ../fw\n"}, "v1.13.1", false},
		{"go.work use framework", map[string]string{
			"app/go.mod":  req("v1.14.0"),
			"go.work":     "go 1.25.0\n\nuse (\n\t./app\n\t./fw\n)\n",
			"fw/go.mod":   "module " + fwModulePath + "\n\ngo 1.25.0\n",
			"app/main.go": "package main\n",
		}, "v1.13.1", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, text := range tc.files {
				writeStaleFile(t, filepath.Join(root, filepath.FromSlash(name)), text)
			}
			dir := root
			if _, ok := tc.files["app/go.mod"]; ok {
				dir = filepath.Join(root, "app")
			}
			got := StaleCLIWarning(dir, tc.cli)
			if (got != "") != tc.want {
				t.Fatalf("StaleCLIWarning = %q, want warning %v", got, tc.want)
			}
			if tc.want {
				for _, s := range []string{tc.cli, "go install " + fwModulePath + "/cmd/fw@", SkipVersionCheckEnv} {
					if !strings.Contains(got, s) {
						t.Errorf("warning %q lacks %q", got, s)
					}
				}
				if strings.Contains(got, "\n") {
					t.Errorf("warning %q is not one line", got)
				}
			}
		})
	}
}

func TestVersionCheckSkipped(t *testing.T) {
	for _, tc := range []struct {
		val  string
		want bool
	}{{"", false}, {"0", false}, {"1", true}, {"true", true}} {
		t.Run("value "+tc.val, func(t *testing.T) {
			t.Setenv(SkipVersionCheckEnv, tc.val)
			if got := VersionCheckSkipped(); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
