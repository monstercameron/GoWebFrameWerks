package devserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// TestAccessibleNamesMatchChrome loads each case of the table testkit is tested
// with (TestIssue220AccessibleNames) in Chrome. The name in the table must be the
// one Chrome's accessibility tree reports, the one the page's own snapshot gives,
// and the one the focus walk of fw_a11y_audit gives.
func TestAccessibleNamesMatchChrome(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "testkit", "testdata", "accname_cases.json"))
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
	f := newA11yBrowser(t)
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			f.eval(`document.body.innerHTML = ` + jsString(tc.HTML) + `; document.getElementById("x").focus(); null`)

			obj, err := f.mb.CDP().EvaluateObject(ctx, `document.getElementById("x")`, a11yObjectGroup)
			if err != nil {
				t.Fatal(err)
			}
			id, err := f.mb.CDP().BackendNodeID(ctx, obj.ObjectID)
			if err != nil {
				t.Fatal(err)
			}
			tree, err := f.mb.CDP().AXTree(ctx)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for i := range tree {
				n := &tree[i]
				if n.BackendDOMNodeID != id || n.Ignored {
					continue
				}
				found = true
				if got := strings.Join(strings.Fields(n.Name.String()), " "); got != tc.Want || n.Role.String() != tc.Role {
					t.Errorf("Chrome: got %s %q, want %s %q", n.Role.String(), got, tc.Role, tc.Want)
				}
			}
			if !found {
				t.Error("Chrome's accessibility tree has no node for #x")
			}

			var page mcpserver.DOMSnapshot
			if _, err := f.ss.srv.Hub().callSessionRPC(ctx, f.sid, "snapshot", map[string]any{}, 30*time.Second, &page); err != nil {
				t.Fatal(err)
			}
			found = false
			for _, n := range snapshotNodes(page.Nodes) {
				if n.Ref != "" && f.idOfRef(n.Ref) == "x" {
					found = true
					if n.Name != tc.Want || n.Role != tc.Role {
						t.Errorf("page snapshot: got %s %q, want %s %q", n.Role, n.Name, tc.Role, tc.Want)
					}
				}
			}
			if !found {
				t.Error("the page snapshot has no node for #x")
			}

			var stop elementInfo
			if err := evalInto(ctx, f.mb.CDP(), focusStopExpr, &stop); err != nil {
				t.Fatal(err)
			}
			if !stop.Body && stop.Name != tc.Want { // a heading or a dialog takes no focus
				t.Errorf("focus walk: got %q, want %q", stop.Name, tc.Want)
			}
		})
	}
}

// TestHiddenCloseGlyphStillLeavesATrap checks that the focus walk reads a close
// button that shows only an aria-hidden "×" as unnamed, and as a way out.
func TestHiddenCloseGlyphStillLeavesATrap(t *testing.T) {
	f := newA11yBrowser(t)
	f.eval(`document.getElementById("t2").innerHTML = '<span aria-hidden="true">×</span>'; null`)
	res := f.audit("")
	unnamed := false
	for _, x := range res.Findings {
		switch id := f.idOfRef(x.Ref); {
		case x.Kind == "focus-trap":
			t.Errorf("got %+v, want no focus trap: the dialog has a close button", x)
		case x.Kind == "missing-name" && id == "t2":
			unnamed = true
		}
	}
	if !unnamed {
		t.Error("the audit did not report that the close button has no name")
	}
	for _, s := range res.FocusOrder {
		if f.idOfRef(s.Ref) == "t2" && s.Name != "" {
			t.Errorf("focus order names the close button %q, want no name", s.Name)
		}
	}
}
