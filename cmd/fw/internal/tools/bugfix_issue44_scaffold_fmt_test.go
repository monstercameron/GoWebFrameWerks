package tools

import (
	"bytes"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestScaffoldOutputIsGofmtClean guards issue #44: every generated Go file must
// already be gofmt-clean, whatever the module name sorts to. Before the fix the
// project imports shared the framework's import group and gofmt reordered them
// for names that sort after "github.com".
func TestScaffoldOutputIsGofmtClean(t *testing.T) {
	templates := []struct {
		name string
		opts ScaffoldOptions
	}{
		{name: "default", opts: ScaffoldOptions{}},
		{name: "local-first", opts: ScaffoldOptions{Template: TemplateLocalFirst}},
		{name: "crud", opts: ScaffoldOptions{Template: TemplateCRUD, Table: "items"}},
	}
	projects := []string{"demo-app", "zeta-app", "zzz", "gowebframe-site", "xray"}

	for _, tc := range templates {
		for _, proj := range projects {
			t.Run(tc.name+"/"+proj, func(t *testing.T) {
				res, err := ScaffoldProjectWithOptions(t.TempDir(), proj, tc.opts)
				if err != nil {
					t.Fatalf("ScaffoldProjectWithOptions() err = %v", err)
				}
				err = filepath.WalkDir(res.ProjectDir, func(path string, d os.DirEntry, err error) error {
					if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
						return err
					}
					src, err := os.ReadFile(path)
					if err != nil {
						return err
					}
					formatted, err := format.Source(src)
					if err != nil {
						t.Errorf("format.Source(%s) err = %v", path, err)
						return nil
					}
					if !bytes.Equal(src, formatted) {
						t.Errorf("%s is not gofmt-clean for module %q:\n%s", path, res.ModuleName, src)
					}
					return nil
				})
				if err != nil {
					t.Fatalf("walk scaffold: %v", err)
				}
			})
		}
	}
}
