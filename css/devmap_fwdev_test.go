//go:build fwdev

package css

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

func TestClassMapRecordsSources(t *testing.T) {
	devhook.ResetStyles()
	t.Cleanup(devhook.ResetStyles)

	_, _, here, _ := runtime.Caller(0)
	base := Style(Color("red"))                                       // here+1
	composed := Style(base, Hover(Color("blue")))                     // here+2
	Global(LayerBase, "nav", DisplayNone())                           // here+3
	RootVars(VarDecl{Name: "--devmap", Value: "1px"})                 // here+4
	NewTokens("devmap", VarDecl{Name: "gap", Value: "2px"})           // here+5
	GlobalMedia(LayerTokens, "(min-width: 1px)", ":root", Gap("3px")) // here+6
	other := Style(Height(Px(9)))
	merged, _ := MergeSheets(composed, other)

	find := func(match func(devhook.StyleMeta) bool) devhook.StyleMeta {
		t.Helper()
		all := devhook.Styles()
		i := slices.IndexFunc(all, match)
		if i < 0 {
			t.Fatalf("no matching record in %+v", all)
		}
		return all[i]
	}
	class := func(name string) devhook.StyleMeta {
		return find(func(m devhook.StyleMeta) bool { return m.Class == name })
	}
	selector := func(sel, prop string) devhook.StyleMeta {
		return find(func(m devhook.StyleMeta) bool { return m.Selector == sel && m.Decls[prop] != "" })
	}
	cases := []struct {
		name  string
		got   devhook.StyleMeta
		line  int
		parts []string
	}{
		{"style", class(base.ClassName()), here + 1, nil},
		{"composed style", class(composed.ClassName()), here + 2, []string{base.ClassName()}},
		{"global", selector("nav", "display"), here + 3, nil},
		{"root vars", selector(":root", "--devmap"), here + 4, nil},
		{"tokens", selector(":root", "--devmap-gap"), here + 5, nil},
		{"global media", selector(":root", "gap"), here + 6, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.HasSuffix(tc.got.File, "devmap_fwdev_test.go") || tc.got.Line != tc.line {
				t.Errorf("got %s:%d, want devmap_fwdev_test.go:%d", tc.got.File, tc.got.Line, tc.line)
			}
			if !slices.Equal(tc.got.Parts, tc.parts) {
				t.Errorf("got parts %v, want %v", tc.got.Parts, tc.parts)
			}
		})
	}
	if got, want := class(composed.ClassName()).Decls["color"], "red"; got != want {
		t.Errorf("got composed base color %q, want %q", got, want)
	}
	if got := class(merged).Parts; !slices.Equal(got, []string{composed.ClassName(), other.ClassName()}) {
		t.Errorf("got merged parts %v, want both inputs", got)
	}
}
