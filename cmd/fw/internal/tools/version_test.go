package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// TestFrameworkRequireVersion covers #45: the framework version a project
// requires is read from single-line and block require forms.
func TestFrameworkRequireVersion(t *testing.T) {
	cases := []struct {
		name string
		mod  string
		want string
	}{
		{name: "single line", mod: "module m\n\nrequire github.com/monstercameron/GoWebFrameWerks v1.6.29\n", want: "v1.6.29"},
		{name: "block", mod: "module m\n\nrequire (\n\tgithub.com/x/y v1.0.0\n\tgithub.com/monstercameron/GoWebFrameWerks v1.5.0 // indirect\n)\n", want: "v1.5.0"},
		{name: "absent", mod: "module m\n\nrequire github.com/x/y v1.0.0\n", want: ""},
		{name: "prefix only is not the module", mod: "require github.com/monstercameron/GoWebFrameWerksX v1.0.0\n", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := frameworkRequireVersion(tc.mod); got != tc.want {
				t.Fatalf("version got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestProjectFrameworkVersionWalksUp checks that a subdirectory resolves the
// go.mod of its enclosing project.
func TestProjectFrameworkVersionWalksUp(t *testing.T) {
	root := t.TempDir()
	mod := "module m\n\nrequire github.com/monstercameron/GoWebFrameWerks v1.4.2\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	got, found, err := ProjectFrameworkVersion(sub)
	if err != nil {
		t.Fatalf("ProjectFrameworkVersion error: %v", err)
	}
	if !found || got != "v1.4.2" {
		t.Fatalf("got (%q, %v), want (v1.4.2, true)", got, found)
	}
}
