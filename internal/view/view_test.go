package view

import (
	"context"
	"testing"
)

func TestDescriptorInterfaceCompliance(t *testing.T) {
	items := []Item{
		Attr{Name: "id", Value: "root"},
		DynamicAttr{Name: "title", Eval: func(TrackToken) string { return "x" }},
		DynamicBoolAttr{Name: "disabled", Eval: func(TrackToken) bool { return true }},
		BindValueItem{},
		BindCheckedItem{},
		BindSelectItem{},
		BindFilesItem{},
		StaticStyle{ClassName: "fw-1"},
		DynamicStyleItem{ClassName: "fw-2"},
		DynamicCSSVarItem{VarName: "--x"},
		ExternalClassItem{ClassName: "ext"},
		EventHandler{Event: "click"},
		RefBinding{},
		MountHook{},
		HeadDirective{Kind: "title", Value: "App"},
	}
	if len(items) != 15 {
		t.Fatalf("got %d items, want 15", len(items))
	}

	nodes := []Node{
		&ElementNode{Tag: "div", Items: items},
		TextNode{Content: "hello"},
		RawHTMLNode{HTML: "<b>ok</b>"},
		&BindTextNode{Eval: func(TrackToken) string { return "a" }},
		&BindIntNode{Eval: func(TrackToken) int { return 42 }},
		&CondNode{},
		&SwitchNode{},
		&ForNode{},
		&AwaitNode{},
		&SuspenseNode{Fallback: NoneNode{}, Child: func(context.Context) Node { return NoneNode{} }},
		&ErrorBoundaryNode{},
		&PortalNode{TargetSelector: "#modal"},
		&PortalSlotNode{ID: "modal"},
		&FragmentNode{},
		NoneNode{},
	}
	for i, n := range nodes {
		if n == nil {
			t.Fatalf("node %d is nil", i)
		}
		var item Item = n
		if item == nil {
			t.Fatalf("node %d failed Item conversion", i)
		}
	}

	st := StaticStyle{
		ClassName: "fw-abc",
		Entries:   []StyleRuleEntry{{Hash: "fw-abc", Layer: "fw-base", CSS: ".fw-abc{display:flex}"}},
	}
	var si StyleItem = st
	if got := si.StyleClassName(); got != "fw-abc" {
		t.Fatalf("StyleClassName() = %q, want %q", got, "fw-abc")
	}
	if got := len(si.StyleEntries()); got != 1 {
		t.Fatalf("len(StyleEntries()) = %d, want 1", got)
	}
}
