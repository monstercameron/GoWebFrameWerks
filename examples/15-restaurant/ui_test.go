//go:build !js || !wasm

package restaurant

import (
	"strings"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

func TestSeatAndOrderFlow(t *testing.T) {
	env := testkit.New(t, testkit.WithApp(NewApp()), testkit.InitialURL("/floor"))
	dom := env.HydrateSSR("/floor")
	if got := dom.ByTestID("table-D1").Text(); !strings.Contains(got, "Free") {
		t.Fatalf("D1 tile got %q, want it to say Free", got)
	}
	dom.ByTestID("table-D1").Click()
	dom.Flush()
	if dom.ByTestID("seat-form") == nil {
		t.Fatalf("seat dialog did not open")
	}
	t.Log(dom.Text())
}

func TestTablePageSSR(t *testing.T) {
	env := testkit.New(t, testkit.WithApp(NewApp()), testkit.InitialURL("/tables/3"))
	ssr := env.RenderSSR("/tables/3")
	i := strings.Index(ssr.HTML, "<main")
	t.Log(ssr.Status, len(ssr.HTML), ssr.HTML[i:min(i+1500, len(ssr.HTML))])
}

// TestHeaderMenusAreExclusiveChoices checks that the role, theme and language
// menus give their items the radio role: only one of each can be in force.
func TestHeaderMenusAreExclusiveChoices(t *testing.T) {
	env := testkit.New(t, testkit.WithApp(NewApp()), testkit.InitialURL("/floor"))
	dom := env.HydrateSSR("/floor")
	for _, id := range []string{"role-menu", "theme-menu", "lang-menu"} {
		t.Run(id, func(t *testing.T) {
			dom.ByTestID(id).Click()
			dom.Flush()
			defer func() { dom.ByTestID(id).Click(); dom.Flush() }()
			popup, _ := dom.ByTestID(id).Attr("aria-controls")
			var radios, checkboxes, checked int
			for _, item := range dom.QueryAll("#" + popup + " li") {
				switch role, _ := item.Attr("role"); role {
				case "menuitemradio":
					radios++
					if v, _ := item.Attr("aria-checked"); v == "true" {
						checked++
					}
				case "menuitemcheckbox":
					checkboxes++
				}
			}
			if radios < 3 || checkboxes != 0 || checked != 1 {
				t.Errorf("got %d radio items, %d checkbox items and %d checked, want 3 or more radios, no checkboxes and exactly one checked", radios, checkboxes, checked)
			}
		})
	}
}
