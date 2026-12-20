package devserver

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestParseStrictRootCSSVarsQuotedCloseBrace(t *testing.T) {
	vars, _, ok := parseStrictRootCSSVars(`:root { --content: "}"; --color: red; }`)
	if !ok {
		t.Fatal("quoted close brace made valid root CSS fail")
	}
	if got, want := vars["--content"], `"}"`; got != want {
		t.Errorf("content got %q, want %q", got, want)
	}
	if got, want := vars["--color"], "red"; got != want {
		t.Errorf("color got %q, want %q", got, want)
	}
}

func TestDiffHotPatchesAllowedChanges(t *testing.T) {
	prev := `package view

import (
	"example.com/css"
	"example.com/h"
	"example.com/tw"
)

const theme = ":root { --surface: #ffffff; --ink: #111111; }"

func Card() any {
	_ = css.Token("brand", "#2563eb")
	_ = css.Var("--accent", "#10b981")
	_ = tw.Class("p-2 bg-white")
	_ = h.T("Hello world")
	return h.Text("Old label")
}
`
	next := `package view

import (
	"example.com/css"
	"example.com/h"
	"example.com/tw"
)

const theme = ":root { --surface: #0f172a; --ink: #111111; }"

func Card() any {
	_ = css.Token("brand", "#1d4ed8")
	_ = css.Var("--accent", "#059669")
	_ = tw.Class("p-4 bg-slate-900")
	_ = h.T("Hello GoWebFrameWerks")
	return h.Text("New label")
}
`
	ops, ok := DiffHotPatches(prev, next)
	if !ok {
		t.Fatalf("expected canHotPatch=true, got false")
	}

	want := []HotPatchOp{
		{Kind: PatchCSSVar, Selector: ":root", Key: "--surface", Value: "#0f172a"},
		{Kind: PatchCSSVar, Selector: ":root", Key: "--brand", Value: "#1d4ed8"},
		{Kind: PatchCSSVar, Selector: ":root", Key: "--accent", Value: "#059669"},
		{Kind: PatchAttr, Selector: `[class="p-2 bg-white"]`, Key: "class", Value: "p-4 bg-slate-900"},
		{Kind: PatchText, Key: "Hello world", Value: "Hello GoWebFrameWerks"},
		{Kind: PatchText, Key: "Old label", Value: "New label"},
	}
	if !reflect.DeepEqual(ops, want) {
		t.Fatalf("DiffHotPatches mismatch:\ngot:  %+v\nwant: %+v", ops, want)
	}
}

func TestDiffHotPatchesHTextFuncLit(t *testing.T) {
	prev := `package view
func Label() any {
	return h.Text(func(_ *rx.Track) string { return "Save" })
}
`
	next := `package view
func Label() any {
	return h.Text(func(_ *rx.Track) string { return "Save changes" })
}
`
	ops, ok := DiffHotPatches(prev, next)
	if !ok {
		t.Fatalf("expected canHotPatch=true for static h.Text func literal")
	}
	want := []HotPatchOp{{Kind: PatchText, Key: "Save", Value: "Save changes"}}
	if !reflect.DeepEqual(ops, want) {
		t.Fatalf("got %+v, want %+v", ops, want)
	}
}

func TestDiffHotPatchesNoOpAndComments(t *testing.T) {
	prev := `package view
func Title() any { return h.T("Dashboard") }
`
	next := `package view
// updated comment only
func Title() any { return h.T("Dashboard") }
`
	ops, ok := DiffHotPatches(prev, next)
	if !ok {
		t.Fatalf("expected canHotPatch=true for comment-only edit")
	}
	if len(ops) != 0 {
		t.Fatalf("expected 0 ops, got %+v", ops)
	}
}

func TestDiffHotPatchesRejectsStructuralChanges(t *testing.T) {
	base := `package view

import "example.com/h"

func Card(n int) any {
	_ = css.Token("--brand", "#111")
	_ = h.T("Hello")
	_ = apiCall("v1")
	return n + 1
}
`
	cases := []struct {
		name string
		next string
	}{
		{
			name: "import changed",
			next: strings.Replace(base, `"example.com/h"`, `"example.com/h2"`, 1),
		},
		{
			name: "signature changed",
			next: strings.Replace(base, "func Card(n int) any", "func Card(n int64) any", 1),
		},
		{
			name: "logic changed",
			next: strings.Replace(base, "return n + 1", "return n + 2", 1),
		},
		{
			name: "token key changed",
			next: strings.Replace(base, `css.Token("--brand", "#111")`, `css.Token("--brand2", "#111")`, 1),
		},
		{
			name: "unapproved string literal changed",
			next: strings.Replace(base, `apiCall("v1")`, `apiCall("v2")`, 1),
		},
		{
			name: "syntax error",
			next: "package view\nfunc broken( {",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops, ok := DiffHotPatches(base, tc.next)
			if ok || len(ops) != 0 {
				t.Fatalf("case %q: expected (nil, false), got (%+v, %v)", tc.name, ops, ok)
			}
		})
	}
}

func TestNewHotPatchPayloadJSON(t *testing.T) {
	p := NewHotPatchPayload(7, []HotPatchOp{
		{Kind: PatchCSSVar, Selector: ":root", Key: "--brand", Value: "#fff"},
	})
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, `"type":"hot-patch"`) || !strings.Contains(s, `"revision":7`) || !strings.Contains(s, `"kind":"css-var"`) {
		t.Fatalf("unexpected JSON payload: %s", s)
	}
}

func TestHotPatchClientJSStrictCSP(t *testing.T) {
	forbidden := []string{"eval", "new Function", "innerHTML", "outerHTML", "document.write"}
	for _, tok := range forbidden {
		if strings.Contains(HotPatchClientJS, tok) {
			t.Fatalf("HotPatchClientJS must not contain forbidden CSP token %q", tok)
		}
	}
	required := []string{"hot-patch", "setProperty", "createTreeWalker", "setAttribute", "css-var", "css-rule", "text", "attr"}
	for _, tok := range required {
		if !strings.Contains(HotPatchClientJS, tok) {
			t.Fatalf("HotPatchClientJS missing expected token %q", tok)
		}
	}
}
