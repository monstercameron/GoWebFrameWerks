//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// A browser submits a form on click of its submit button (or of a descendant
// of it, or of a button elsewhere that names the form), but only after
// constraint validation passes unless novalidate/formnovalidate is set
// (HTML form submission and constraint validation). The client uses the
// browser behaviour, so these expectations are the browser's.
func TestBugfixIssue22FormSubmitMatchesBrowser(t *testing.T) {
	type counts struct{ submits, invalids int }
	cases := []struct {
		name        string
		view        func(c *counts) h.Node
		act         func(dom *testkit.TestDOM)
		wantSubmit  int
		wantInvalid int
	}{
		{
			name: "required empty blocks click submit",
			view: func(c *counts) h.Node {
				return h.Form(h.OnSubmit(func(h.Event) { c.submits++ }),
					h.Input(h.TestID("name"), h.Required(true), h.OnInvalid(func(h.Event) { c.invalids++ })),
					h.Button(h.TestID("go"), h.Type("submit"), h.T("go")),
				)
			},
			act:         func(dom *testkit.TestDOM) { dom.ByTestID("go").Click() },
			wantSubmit:  0,
			wantInvalid: 1,
		},
		{
			name: "required filled submits",
			view: func(c *counts) h.Node {
				return h.Form(h.OnSubmit(func(h.Event) { c.submits++ }),
					h.Input(h.TestID("name"), h.Required(true)),
					h.Button(h.TestID("go"), h.T("go")),
				)
			},
			act:        func(dom *testkit.TestDOM) { dom.ByTestID("name").Input("ada"); dom.ByTestID("go").Click() },
			wantSubmit: 1,
		},
		{
			name: "click on icon inside submit button submits",
			view: func(c *counts) h.Node {
				return h.Form(h.OnSubmit(func(h.Event) { c.submits++ }),
					h.Button(h.TestID("go"), h.Span(h.TestID("icon"), h.T("x"))),
				)
			},
			act:        func(dom *testkit.TestDOM) { dom.ByTestID("icon").Click() },
			wantSubmit: 1,
		},
		{
			name: "button with form attribute submits the named form",
			view: func(c *counts) h.Node {
				return h.Div(
					h.Form(h.ID("f"), h.OnSubmit(func(h.Event) { c.submits++ })),
					h.Button(h.TestID("go"), h.Attr("form", "f"), h.T("go")),
				)
			},
			act:        func(dom *testkit.TestDOM) { dom.ByTestID("go").Click() },
			wantSubmit: 1,
		},
		{
			name: "input type submit submits",
			view: func(c *counts) h.Node {
				return h.Form(h.OnSubmit(func(h.Event) { c.submits++ }),
					h.Input(h.TestID("go"), h.Type("submit")),
				)
			},
			act:        func(dom *testkit.TestDOM) { dom.ByTestID("go").Click() },
			wantSubmit: 1,
		},
		{
			name: "type button does not submit",
			view: func(c *counts) h.Node {
				return h.Form(h.OnSubmit(func(h.Event) { c.submits++ }),
					h.Button(h.TestID("go"), h.Type("button"), h.T("go")),
				)
			},
			act:        func(dom *testkit.TestDOM) { dom.ByTestID("go").Click() },
			wantSubmit: 0,
		},
		{
			name: "novalidate form skips validation",
			view: func(c *counts) h.Node {
				return h.Form(h.Attr("novalidate", ""), h.OnSubmit(func(h.Event) { c.submits++ }),
					h.Input(h.Required(true)),
					h.Button(h.TestID("go"), h.T("go")),
				)
			},
			act:        func(dom *testkit.TestDOM) { dom.ByTestID("go").Click() },
			wantSubmit: 1,
		},
		{
			name: "formnovalidate on submitter skips validation",
			view: func(c *counts) h.Node {
				return h.Form(h.OnSubmit(func(h.Event) { c.submits++ }),
					h.Input(h.Required(true)),
					h.Button(h.TestID("go"), h.Attr("formnovalidate", ""), h.T("go")),
				)
			},
			act:        func(dom *testkit.TestDOM) { dom.ByTestID("go").Click() },
			wantSubmit: 1,
		},
		{
			name: "pattern mismatch blocks submit",
			view: func(c *counts) h.Node {
				return h.Form(h.OnSubmit(func(h.Event) { c.submits++ }),
					h.Input(h.TestID("code"), h.Attr("pattern", "[0-9]{3}"), h.OnInvalid(func(h.Event) { c.invalids++ })),
					h.Button(h.TestID("go"), h.T("go")),
				)
			},
			act:         func(dom *testkit.TestDOM) { dom.ByTestID("code").Input("12"); dom.ByTestID("go").Click() },
			wantSubmit:  0,
			wantInvalid: 1,
		},
		{
			name: "invalid email blocks submit",
			view: func(c *counts) h.Node {
				return h.Form(h.OnSubmit(func(h.Event) { c.submits++ }),
					h.Input(h.TestID("mail"), h.Type("email"), h.OnInvalid(func(h.Event) { c.invalids++ })),
					h.Button(h.TestID("go"), h.T("go")),
				)
			},
			act:         func(dom *testkit.TestDOM) { dom.ByTestID("mail").Input("not-an-email"); dom.ByTestID("go").Click() },
			wantSubmit:  0,
			wantInvalid: 1,
		},
		{
			name: "disabled submit button does not submit",
			view: func(c *counts) h.Node {
				return h.Form(h.OnSubmit(func(h.Event) { c.submits++ }),
					h.Button(h.TestID("go"), h.Disabled(true), h.T("go")),
				)
			},
			act:        func(dom *testkit.TestDOM) { dom.ByTestID("go").Click() },
			wantSubmit: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var c counts
			dom := testkit.Mount(t, func(context.Context) h.Node { return tc.view(&c) })
			tc.act(dom)
			if c.submits != tc.wantSubmit {
				t.Errorf("submit handler calls got %d, want %d", c.submits, tc.wantSubmit)
			}
			if c.invalids != tc.wantInvalid {
				t.Errorf("invalid handler calls got %d, want %d", c.invalids, tc.wantInvalid)
			}
		})
	}
}
