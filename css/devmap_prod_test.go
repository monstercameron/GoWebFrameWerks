//go:build !fwdev

package css

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
)

// Without the fwdev tag, as in a production build, nothing records styles.
func TestClassMapAbsentWithoutFWDev(t *testing.T) {
	base := Style(Color("red"))
	composed := Style(base, Hover(Color("blue")))
	MergeSheets(base, composed)
	Global(LayerBase, "nav", DisplayNone())
	RootVars(VarDecl{Name: "--devmap", Value: "1px"})
	NewTokens("devmap", VarDecl{Name: "gap", Value: "2px"})
	if devhook.Enabled {
		t.Errorf("devhook.Enabled = true, want false")
	}
	if got := devhook.Styles(); got != nil {
		t.Errorf("devhook.Styles() = %v, want nil", got)
	}
	if devhook.HasStyle(base.ClassName()) {
		t.Errorf("devhook.HasStyle(%q) = true, want false", base.ClassName())
	}
}
