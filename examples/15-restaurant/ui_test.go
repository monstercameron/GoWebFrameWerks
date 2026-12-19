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
