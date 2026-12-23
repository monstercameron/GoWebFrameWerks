//go:build !js || !wasm

package testkit_test

import (
	"context"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/testkit"
)

// TestIssue254ElementKeyEventsTargetEditable verifies that keyboard events
// dispatched on a TestEl derive h.Event.TargetEditable from the element
// following browser rules, leave non-keyboard events false, and honour an
// explicit TargetEditable: true in testkit.EventData.
func TestIssue254ElementKeyEventsTargetEditable(t *testing.T) {
	cases := []struct {
		name  string
		build func(onEv func(h.Event)) h.Node
		event string
		data  testkit.EventData
		want  bool
	}{
		{
			name: "input",
			build: func(onEv func(h.Event)) h.Node {
				return h.Input(h.TestID("target"), h.OnKeyDown(onEv))
			},
			event: "keydown",
			data:  testkit.EventData{Key: "z", CtrlKey: true},
			want:  true,
		},
		{
			name: "textarea",
			build: func(onEv func(h.Event)) h.Node {
				return h.Textarea(h.TestID("target"), h.OnKeyDown(onEv))
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  true,
		},
		{
			name: "select",
			build: func(onEv func(h.Event)) h.Node {
				return h.Select(h.TestID("target"), h.OnKeyDown(onEv), h.Option(h.Value("a"), h.T("A")))
			},
			event: "keydown",
			data:  testkit.EventData{Key: "ArrowDown"},
			want:  true,
		},
		{
			name: "contenteditable_empty",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(h.TestID("target"), h.Attr("contenteditable", ""), h.OnKeyDown(onEv))
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  true,
		},
		{
			name: "contenteditable_true",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(h.TestID("target"), h.Attr("contenteditable", "true"), h.OnKeyDown(onEv))
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  true,
		},
		{
			name: "contenteditable_true_mixed_case",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(h.TestID("target"), h.Attr("ContentEditable", "TRUE"), h.OnKeyDown(onEv))
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  true,
		},
		{
			name: "contenteditable_plaintext_only",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(h.TestID("target"), h.Attr("contenteditable", "PlainText-Only"), h.OnKeyDown(onEv))
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  true,
		},
		{
			name: "contenteditable_nested_child",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(
					h.Attr("contenteditable", "true"),
					h.Span(h.Strong(h.TestID("target"), h.OnKeyDown(onEv), h.T("hi"))),
				)
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  true,
		},
		{
			name: "contenteditable_invalid_inherits_true",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(
					h.Attr("contenteditable", "true"),
					h.Div(
						h.Attr("contenteditable", "invalid"),
						h.Span(h.TestID("target"), h.OnKeyDown(onEv), h.T("hi")),
					),
				)
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  true,
		},
		{
			name: "contenteditable_invalid_without_host",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(h.TestID("target"), h.Attr("contenteditable", "invalid"), h.OnKeyDown(onEv))
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  false,
		},
		{
			name: "contenteditable_false_inside_host",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(
					h.Attr("contenteditable", "true"),
					h.Div(
						h.Attr("contenteditable", "false"),
						h.Span(h.TestID("target"), h.OnKeyDown(onEv), h.T("locked")),
					),
				)
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  false,
		},
		{
			name: "contenteditable_false_upper_inside_host",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(
					h.Attr("contenteditable", "true"),
					h.Div(h.TestID("target"), h.Attr("contenteditable", "FALSE"), h.OnKeyDown(onEv)),
				)
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  false,
		},
		{
			name: "contenteditable_reenabled_inside_false",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(
					h.Attr("contenteditable", "true"),
					h.Div(
						h.Attr("contenteditable", "false"),
						h.Div(
							h.Attr("contenteditable", "true"),
							h.Span(h.TestID("target"), h.OnKeyDown(onEv)),
						),
					),
				)
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  true,
		},
		{
			name: "plain_div",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(h.TestID("target"), h.OnKeyDown(onEv))
			},
			event: "keydown",
			data:  testkit.EventData{Key: "a"},
			want:  false,
		},
		{
			name: "click_on_input_is_false",
			build: func(onEv func(h.Event)) h.Node {
				return h.Input(h.TestID("target"), h.OnClick(onEv))
			},
			event: "click",
			data:  testkit.EventData{},
			want:  false,
		},
		{
			name: "explicit_true_on_plain_div",
			build: func(onEv func(h.Event)) h.Node {
				return h.Div(h.TestID("target"), h.OnKeyDown(onEv))
			},
			event: "keydown",
			data:  testkit.EventData{Key: "z", CtrlKey: true, TargetEditable: true},
			want:  true,
		},
		{
			name: "keyup_on_input",
			build: func(onEv func(h.Event)) h.Node {
				return h.Input(h.TestID("target"), h.OnKeyUp(onEv))
			},
			event: "keyup",
			data:  testkit.EventData{Key: "a"},
			want:  true,
		},
		{
			name: "keypress_on_input",
			build: func(onEv func(h.Event)) h.Node {
				return h.Input(h.TestID("target"), h.On("keypress", onEv))
			},
			event: "keypress",
			data:  testkit.EventData{Key: "a"},
			want:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			got := false
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return tc.build(func(e h.Event) {
					called = true
					got = e.TargetEditable()
				})
			})
			dom.ByTestID("target").DispatchEventData(tc.event, tc.data)
			if !called {
				t.Fatalf("handler for %q was not called", tc.event)
			}
			if got != tc.want {
				t.Fatalf("TargetEditable() = got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestIssue254FormCtrlZFromExternalAPI exercises the scenario from issue #254
// using only the public h and testkit APIs: a form handles Ctrl+Z on a
// non-editable control and leaves it alone when the key comes from a text
// field.
func TestIssue254FormCtrlZFromExternalAPI(t *testing.T) {
	undos := 0
	dom := testkit.Mount(t, func(context.Context) h.Node {
		return h.Form(
			h.OnKeyDown(func(e h.Event) {
				if e.CtrlKey() && e.Key() == "z" && !e.TargetEditable() {
					e.PreventDefault()
					undos++
				}
			}),
			h.Input(h.TestID("field")),
			h.Button(h.TestID("btn"), h.Type("button"), h.T("Step")),
		)
	})

	if prevented := dom.ByTestID("field").DispatchEventData("keydown", testkit.EventData{Key: "z", CtrlKey: true}); prevented {
		t.Fatalf("Ctrl+Z on input: prevented = got %v, want %v", prevented, false)
	}
	if undos != 0 {
		t.Fatalf("Ctrl+Z on input: undos = got %d, want %d", undos, 0)
	}

	if prevented := dom.ByTestID("btn").DispatchEventData("keydown", testkit.EventData{Key: "z", CtrlKey: true}); !prevented {
		t.Fatalf("Ctrl+Z on button: prevented = got %v, want %v", prevented, true)
	}
	if undos != 1 {
		t.Fatalf("Ctrl+Z on button: undos = got %d, want %d", undos, 1)
	}
}

// TestIssue254KeyHelpersTargetEditable checks that KeyDown, UserEvent.Press,
// UserEvent.Type, and UserEvent.Tab populate TargetEditable for keyboard events
// and leave non-keyboard events (such as input) false.
func TestIssue254KeyHelpersTargetEditable(t *testing.T) {
	t.Run("KeyDown", func(t *testing.T) {
		var inputEditable, divEditable bool
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Div(
				h.Input(h.TestID("inp"), h.OnKeyDown(func(e h.Event) { inputEditable = e.TargetEditable() })),
				h.Div(h.TestID("div"), h.OnKeyDown(func(e h.Event) { divEditable = e.TargetEditable() })),
			)
		})
		dom.ByTestID("inp").KeyDown("Enter")
		dom.ByTestID("div").KeyDown("Enter")
		if !inputEditable {
			t.Fatalf("KeyDown on input: TargetEditable = got %v, want %v", inputEditable, true)
		}
		if divEditable {
			t.Fatalf("KeyDown on div: TargetEditable = got %v, want %v", divEditable, false)
		}
	})

	t.Run("UserType", func(t *testing.T) {
		var downEditable, inputEditable, upEditable bool
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Input(
				h.TestID("inp"),
				h.OnKeyDown(func(e h.Event) { downEditable = e.TargetEditable() }),
				h.OnInput(func(e h.Event) { inputEditable = e.TargetEditable() }),
				h.OnKeyUp(func(e h.Event) { upEditable = e.TargetEditable() }),
			)
		})
		testkit.NewUser(dom.Env()).Type(dom.ByTestID("inp"), "a")
		if !downEditable || !upEditable {
			t.Fatalf("Type key events: got down=%v up=%v, want true/true", downEditable, upEditable)
		}
		if inputEditable {
			t.Fatalf("Type input event: TargetEditable = got %v, want %v", inputEditable, false)
		}
	})

	t.Run("UserPress", func(t *testing.T) {
		var taDown, taUp, btnDown, btnUp bool
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Div(
				h.Textarea(
					h.TestID("ta"),
					h.OnKeyDown(func(e h.Event) { taDown = e.TargetEditable() }),
					h.OnKeyUp(func(e h.Event) { taUp = e.TargetEditable() }),
				),
				h.Button(
					h.TestID("btn"),
					h.OnKeyDown(func(e h.Event) { btnDown = e.TargetEditable() }),
					h.OnKeyUp(func(e h.Event) { btnUp = e.TargetEditable() }),
				),
			)
		})
		user := testkit.NewUser(dom.Env())
		user.Press(dom.ByTestID("ta"), "Escape")
		user.Press(dom.ByTestID("btn"), "Escape")
		if !taDown || !taUp {
			t.Fatalf("Press on textarea: got down=%v up=%v, want true/true", taDown, taUp)
		}
		if btnDown || btnUp {
			t.Fatalf("Press on button: got down=%v up=%v, want false/false", btnDown, btnUp)
		}
	})

	t.Run("UserTab", func(t *testing.T) {
		var inpDown, btnUp bool
		dom := testkit.Mount(t, func(context.Context) h.Node {
			return h.Div(
				h.Input(h.TestID("inp"), h.OnKeyDown(func(e h.Event) { inpDown = e.TargetEditable() })),
				h.Button(h.TestID("btn"), h.OnKeyUp(func(e h.Event) { btnUp = e.TargetEditable() })),
			)
		})
		user := testkit.NewUser(dom.Env())
		user.Click(dom.ByTestID("inp"))
		user.Tab()
		if !inpDown {
			t.Fatalf("Tab keydown on input: TargetEditable = got %v, want %v", inpDown, true)
		}
		if btnUp {
			t.Fatalf("Tab keyup on button: TargetEditable = got %v, want %v", btnUp, false)
		}
	})
}

// TestIssue254GlobalDispatchTargetEditable checks document and window key
// dispatches with and without a focused element, and confirms the DOM lock is
// released before handlers run.
func TestIssue254GlobalDispatchTargetEditable(t *testing.T) {
	cases := []struct {
		name     string
		focus    string // "", "inp", "ce", "ce-false", "btn"
		event    string
		data     testkit.EventData
		wantEdit bool
	}{
		{name: "unfocused_default", focus: "", event: "keydown", data: testkit.EventData{Key: "/"}, wantEdit: false},
		{name: "unfocused_explicit_true", focus: "", event: "keydown", data: testkit.EventData{Key: "/", TargetEditable: true}, wantEdit: true},
		{name: "focused_input", focus: "inp", event: "keydown", data: testkit.EventData{Key: "/"}, wantEdit: true},
		{name: "focused_contenteditable_child", focus: "ce", event: "keydown", data: testkit.EventData{Key: "/"}, wantEdit: true},
		{name: "focused_contenteditable_false", focus: "ce-false", event: "keydown", data: testkit.EventData{Key: "/"}, wantEdit: false},
		{name: "focused_button", focus: "btn", event: "keydown", data: testkit.EventData{Key: "/"}, wantEdit: false},
		{name: "focused_button_explicit_true", focus: "btn", event: "keydown", data: testkit.EventData{Key: "/", TargetEditable: true}, wantEdit: true},
		{name: "focused_input_click_is_false", focus: "inp", event: "click", data: testkit.EventData{}, wantEdit: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inpRef := &h.ElRef{}
			ceRef := &h.ElRef{}
			ceFalseRef := &h.ElRef{}
			btnRef := &h.ElRef{}
			probeRef := &h.ElRef{}

			var docCalled, winCalled bool
			var docEdit, winEdit bool
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return h.Div(
					h.OnDocument(tc.event, func(e h.Event) {
						docCalled = true
						docEdit = e.TargetEditable()
						// Taking the DOM write lock inside a handler would
						// deadlock if dispatchGlobalEvent held d.mu.
						probeRef.Blur()
					}),
					h.OnWindow(tc.event, func(e h.Event) {
						winCalled = true
						winEdit = e.TargetEditable()
						probeRef.Blur()
					}),
					h.Input(h.ID("inp"), h.Ref(inpRef)),
					h.Div(
						h.Attr("contenteditable", "true"),
						h.Span(h.ID("ce"), h.Ref(ceRef)),
						h.Div(h.Attr("contenteditable", "false"), h.Span(h.ID("ce-false"), h.Ref(ceFalseRef))),
					),
					h.Button(h.ID("btn"), h.Ref(btnRef), h.T("Go")),
					h.Span(h.Ref(probeRef)),
				)
			})

			switch tc.focus {
			case "inp":
				inpRef.Focus()
			case "ce":
				ceRef.Focus()
			case "ce-false":
				ceFalseRef.Focus()
			case "btn":
				btnRef.Focus()
			}

			dom.DispatchDocumentEventData(tc.event, tc.data)
			dom.DispatchWindowEventData(tc.event, tc.data)

			if !docCalled || !winCalled {
				t.Fatalf("handlers called: got doc=%v win=%v, want true/true", docCalled, winCalled)
			}
			if docEdit != tc.wantEdit {
				t.Fatalf("document TargetEditable() = got %v, want %v", docEdit, tc.wantEdit)
			}
			if winEdit != tc.wantEdit {
				t.Fatalf("window TargetEditable() = got %v, want %v", winEdit, tc.wantEdit)
			}
		})
	}
}

// TestIssue254ShortcutSkipEditablePublicAPI verifies h.Shortcut with
// h.SkipEditable using only the public testkit API: focused editable elements
// and explicit TargetEditable: true both suppress the shortcut, while
// unfocused or non-editable focus lets it fire.
func TestIssue254ShortcutSkipEditablePublicAPI(t *testing.T) {
	cases := []struct {
		name        string
		focus       string // "", "inp", "ta", "sel", "ce", "btn"
		blur        bool
		data        testkit.EventData
		wantCalls   int
		wantPrevent bool
	}{
		{name: "unfocused", data: testkit.EventData{Key: "/"}, wantCalls: 1, wantPrevent: true},
		{name: "unfocused_explicit_editable", data: testkit.EventData{Key: "/", TargetEditable: true}, wantCalls: 0, wantPrevent: false},
		{name: "focused_input", focus: "inp", data: testkit.EventData{Key: "/"}, wantCalls: 0, wantPrevent: false},
		{name: "focused_textarea", focus: "ta", data: testkit.EventData{Key: "/"}, wantCalls: 0, wantPrevent: false},
		{name: "focused_select", focus: "sel", data: testkit.EventData{Key: "/"}, wantCalls: 0, wantPrevent: false},
		{name: "focused_contenteditable", focus: "ce", data: testkit.EventData{Key: "/"}, wantCalls: 0, wantPrevent: false},
		{name: "blurred_input", focus: "inp", blur: true, data: testkit.EventData{Key: "/"}, wantCalls: 1, wantPrevent: true},
		{name: "focused_button", focus: "btn", data: testkit.EventData{Key: "/"}, wantCalls: 1, wantPrevent: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inpRef := &h.ElRef{}
			taRef := &h.ElRef{}
			selRef := &h.ElRef{}
			ceRef := &h.ElRef{}
			btnRef := &h.ElRef{}

			calls := 0
			dom := testkit.Mount(t, func(context.Context) h.Node {
				return h.Div(
					h.Shortcut("/", func(h.Event) { calls++ }, h.SkipEditable()),
					h.Input(h.ID("inp"), h.Ref(inpRef)),
					h.Textarea(h.ID("ta"), h.Ref(taRef)),
					h.Select(h.ID("sel"), h.Ref(selRef)),
					h.Div(h.ID("ce"), h.Attr("contenteditable", "true"), h.Ref(ceRef)),
					h.Button(h.ID("btn"), h.Ref(btnRef), h.T("Go")),
				)
			})

			var ref *h.ElRef
			switch tc.focus {
			case "inp":
				ref = inpRef
			case "ta":
				ref = taRef
			case "sel":
				ref = selRef
			case "ce":
				ref = ceRef
			case "btn":
				ref = btnRef
			}
			if ref != nil {
				ref.Focus()
				if tc.blur {
					ref.Blur()
				}
			}

			prevented := dom.DispatchDocumentEventData("keydown", tc.data)
			if calls != tc.wantCalls {
				t.Fatalf("shortcut calls = got %d, want %d", calls, tc.wantCalls)
			}
			if prevented != tc.wantPrevent {
				t.Fatalf("prevented = got %v, want %v", prevented, tc.wantPrevent)
			}
		})
	}
}
