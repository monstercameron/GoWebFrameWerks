//go:build js && wasm

package app

import (
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// Issue #25 CL-03: the string-based fast mount must not be used for a subtree
// the HTML parser would restructure (block inside p, nested a/button/form/li,
// non-table children of table, table parts outside a table). Those subtrees
// take the createElement path so element indices stay correct.

func TestBugfixIssue25ParserRestructureGuard(t *testing.T) {
	tests := []struct {
		name     string
		node     h.Node
		wantSafe bool
	}{
		{"div in p", h.P(h.Div(h.T("block in p"))), false},
		{"div in span in p", h.P(h.Span(h.Div(h.T("x")))), false},
		{"p in p", h.P(h.P(h.T("x"))), false},
		{"a in a", h.A(h.A(h.T("x"))), false},
		{"a in span in a", h.A(h.Span(h.A(h.T("x")))), false},
		{"button in button", h.Button(h.Button(h.T("x"))), false},
		{"form in form", h.Form(h.Form(h.T("x"))), false},
		{"li in li", h.Li(h.Li(h.T("x"))), false},
		{"div in table", h.Table(h.Div(h.T("x"))), false},
		{"tr in div", h.Div(h.Tr(h.Td(h.T("x")))), false},
		{"tbody in table", h.Table(h.Tbody(h.Tr(h.Td(h.T("x"))))), true},
		{"option in select", h.Select(h.Option(h.T("x"))), true},
		{"div in select", h.Select(h.Div(h.T("x"))), false},
		{"em in p", h.P(h.Strong(h.Em(h.T("x")))), true},
		{"p in div", h.Div(h.P(h.Span(h.T("x")))), true},
		{"list nesting", h.Ul(h.Li(h.A(h.T("x")))), true},
		{"col in colgroup", h.Table(h.Colgroup(h.Col()), h.Tbody(h.Tr(h.Td(h.T("x"))))), true},
		{"col in table", h.Table(h.Col()), false},
		{"col in div", h.Div(h.Col()), false},
		{"text in table", h.Table(h.T("stray")), false},
		{"text in tbody", h.Table(h.Tbody(h.T("stray"))), false},
		{"text in thead", h.Table(h.Thead(h.T("stray"))), false},
		{"text in tfoot", h.Table(h.Tfoot(h.T("stray"))), false},
		{"text in tr", h.Table(h.Tbody(h.Tr(h.T("stray")))), false},
		{"whitespace text in table parts", h.Table(h.T(" "), h.Tbody(h.T("\n"), h.Tr(h.T("\t"), h.Td(h.T("x"))))), true},
		{"text in td", h.Table(h.Tbody(h.Tr(h.Td(h.T("ok"))))), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			el, ok := tc.node.(*view.ElementNode)
			if !ok {
				t.Fatalf("builder returned %T, want *view.ElementNode", tc.node)
			}
			if got := parserSafeSubtree(el); got != tc.wantSafe {
				t.Fatalf("parserSafeSubtree got %v, want %v", got, tc.wantSafe)
			}
		})
	}
}

// canFastMountChild runs for children of a subtree that canFastMountElement
// already accepted, so it must not walk the subtree again (O(n*depth)).
func TestCanFastMountChildDoesNotRewalkSubtree(t *testing.T) {
	el, ok := h.P(h.Div(h.T("x"))).(*view.ElementNode)
	if !ok {
		t.Fatal("builder did not return *view.ElementNode")
	}
	if parserSafeSubtree(el) {
		t.Fatal("setup: p > div should be parser-unsafe")
	}
	if !canFastMountChild(el, false) {
		t.Fatal("canFastMountChild repeated the parser walk; the root check owns it")
	}
}
