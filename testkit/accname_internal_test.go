//go:build !js || !wasm

package testkit

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
)

// TestIssue220AccessibleNames checks testkit against the names in
// testdata/accname_cases.json. TestAccessibleNamesMatchChrome in
// cmd/fw/internal/devserver checks the same file against Chrome's
// accessibility tree, so the two cannot drift apart.
func TestIssue220AccessibleNames(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "accname_cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Name, Role, HTML, Want string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			dom := Mount(t, func(context.Context) h.Node { return h.Div() })
			dom.root.children = parseHTMLFragment(tc.HTML)
			for _, c := range dom.root.children {
				c.parent = dom.root
			}
			x := dom.findByID("x")
			if got := accessibleNameLocked(dom.root, x); got != tc.Want {
				t.Errorf("name of %s: got %q, want %q", tc.HTML, got, tc.Want)
			}
			if got := implicitRole(x); got != tc.Role {
				t.Errorf("role of %s: got %q, want %q", tc.HTML, got, tc.Role)
			}
			if tc.Want != "" {
				if got := dom.ByRole(tc.Role, tc.Want).node; got != x {
					t.Errorf("ByRole(%q, %q) did not find #x in %s", tc.Role, tc.Want, tc.HTML)
				}
			}
		})
	}
}
