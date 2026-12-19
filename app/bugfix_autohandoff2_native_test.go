//go:build !js || !wasm

package app

import (
	"strings"
	"testing"
)

func TestBugfixAutoHandoff2SharedTrustedTypesSlot(t *testing.T) {
	const slot = "__FW_TT__"
	scripts := map[string]string{
		"AutoBridgeScript":   AutoBridgeScript,
		"ServerIslandScript": ServerIslandScript,
	}
	for name, src := range scripts {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(src, "w."+slot) {
				t.Errorf("%s does not use window.%s", name, slot)
			}
			if strings.Contains(src, "__fwTT") {
				t.Errorf("%s still uses the private __fwTT cache slot", name)
			}
			if got := strings.Count(src, `createPolicy?.("fw"`) + strings.Count(src, `createPolicy("fw"`); got != 1 {
				t.Errorf("got %d createPolicy(\"fw\") calls in %s, want 1", got, name)
			}
		})
	}
}

func TestBugfixAutoHandoff2DiscoverIslandsSkipsRawText(t *testing.T) {
	const real = `<div data-fw-island="real" data-fw-island-trigger="load"></div>`
	const fake = `<div data-fw-island="fake"></div>`
	tests := []struct {
		name string
		html string
		want []string
	}{
		{"json script", `<script type="application/json">{"h":"` + fake + `"}</script>` + real, []string{"real"}},
		{"js string with close-tag lookalike", `<script>var s="</scriptx>` + fake + `";</script>` + real, []string{"real"}},
		{"uppercase tags", `<SCRIPT>` + fake + `</SCRIPT>` + real, []string{"real"}},
		{"style", `<style>/* ` + fake + ` */</style>` + real, []string{"real"}},
		{"textarea", `<textarea>` + fake + `</textarea>` + real, []string{"real"}},
		{"script with attrs", `<script nonce="x" async>` + fake + `</script >` + real, []string{"real"}},
		{"unterminated script", real + `<script>` + fake, []string{"real"}},
		{"island before and after", real + `<script>` + fake + `</script>` + `<div data-fw-island="after"></div>`, []string{"real", "after"}},
		{"no raw text", real, []string{"real"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, is := range DiscoverIslands(tc.html) {
				got = append(got, is.Name)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
