package view

import (
	"context"
	"sync"
	"testing"
)

func TestUnitSecurityAllDescriptorZeroAndNilReceivers(t *testing.T) {
	// Zero-value value-receiver Items (including UnmountHook, GlobalEventHandler, ItemGroup).
	items := []struct {
		name string
		item Item
	}{
		{name: "Attr", item: Attr{}},
		{name: "DynamicAttr", item: DynamicAttr{}},
		{name: "DynamicBoolAttr", item: DynamicBoolAttr{}},
		{name: "BindValueItem", item: BindValueItem{}},
		{name: "BindCheckedItem", item: BindCheckedItem{}},
		{name: "BindSelectItem", item: BindSelectItem{}},
		{name: "BindFilesItem", item: BindFilesItem{}},
		{name: "StaticStyle", item: StaticStyle{}},
		{name: "DynamicStyleItem", item: DynamicStyleItem{}},
		{name: "DynamicCSSVarItem", item: DynamicCSSVarItem{}},
		{name: "ExternalClassItem", item: ExternalClassItem{}},
		{name: "EventHandler", item: EventHandler{}},
		{name: "GlobalEventHandler", item: GlobalEventHandler{}},
		{name: "ItemGroup", item: ItemGroup{}},
		{name: "RefBinding", item: RefBinding{}},
		{name: "MountHook", item: MountHook{}},
		{name: "UnmountHook", item: UnmountHook{}},
		{name: "HeadDirective", item: HeadDirective{}},
	}
	for _, tc := range items {
		t.Run("item_"+tc.name, func(t *testing.T) {
			if tc.item == nil {
				t.Fatalf("item %s is nil", tc.name)
			}
			// Calling marker method directly ensures no unexpected panic on zero value.
			tc.item.isViewItem()
		})
	}

	// Typed-nil pointer receivers and zero-value value receivers for every Node type.
	nodes := []struct {
		name string
		node Node
	}{
		{name: "nil_ElementNode", node: (*ElementNode)(nil)},
		{name: "zero_TextNode", node: TextNode{}},
		{name: "zero_RawHTMLNode", node: RawHTMLNode{}},
		{name: "nil_BindTextNode", node: (*BindTextNode)(nil)},
		{name: "nil_BindIntNode", node: (*BindIntNode)(nil)},
		{name: "nil_CondNode", node: (*CondNode)(nil)},
		{name: "nil_SwitchNode", node: (*SwitchNode)(nil)},
		{name: "nil_ForNode", node: (*ForNode)(nil)},
		{name: "nil_AwaitNode", node: (*AwaitNode)(nil)},
		{name: "nil_SuspenseNode", node: (*SuspenseNode)(nil)},
		{name: "nil_ErrorBoundaryNode", node: (*ErrorBoundaryNode)(nil)},
		{name: "nil_PortalNode", node: (*PortalNode)(nil)},
		{name: "nil_PortalSlotNode", node: (*PortalSlotNode)(nil)},
		{name: "nil_FragmentNode", node: (*FragmentNode)(nil)},
		{name: "zero_NoneNode", node: NoneNode{}},
	}
	for _, tc := range nodes {
		t.Run("node_"+tc.name, func(t *testing.T) {
			tc.node.isViewItem()
			tc.node.isViewNode()
		})
	}
}

func TestUnitSecurityStaticStyleInvariants(t *testing.T) {
	t.Run("zero_value", func(t *testing.T) {
		var s StaticStyle
		var si StyleItem = s
		if got := si.StyleClassName(); got != "" {
			t.Errorf("zero StaticStyle.StyleClassName() = %q, want %q", got, "")
		}
		if got := si.StyleEntries(); got != nil {
			t.Errorf("zero StaticStyle.StyleEntries() = %v, want nil", got)
		}
	})

	t.Run("multi_entry", func(t *testing.T) {
		entries := []StyleRuleEntry{
			{Hash: "fw-1", Layer: "fw-base", CSS: ".fw-1{display:block}"},
			{Hash: "fw-2", Layer: "fw-when", CSS: ".fw-2{color:red}"},
		}
		s := StaticStyle{ClassName: "fw-1", Entries: entries}
		if got := s.StyleClassName(); got != "fw-1" {
			t.Errorf("StyleClassName() = %q, want %q", got, "fw-1")
		}
		gotEntries := s.StyleEntries()
		if len(gotEntries) != 2 {
			t.Fatalf("len(StyleEntries()) = %d, want 2", len(gotEntries))
		}
		if gotEntries[0] != entries[0] || gotEntries[1] != entries[1] {
			t.Errorf("StyleEntries() = %+v, want %+v", gotEntries, entries)
		}
	})
}

func TestUnitSecurityDocumentDelegatorLifecycle(t *testing.T) {
	// Reset global default delegator on entry and teardown so tests never leak state.
	prev, _ := DocumentDelegatorFromContext(nil)
	SetDefaultDocumentDelegator(nil)
	t.Cleanup(func() {
		SetDefaultDocumentDelegator(prev)
	})

	makeDelegator := func(tag string, calls *[]string) DocumentDelegator {
		return func(event, selector string, fn func(EventData, ElementHandle)) func() {
			*calls = append(*calls, tag+":"+event+":"+selector)
			if fn != nil {
				fn(EventData{Type: event}, nil)
			}
			return func() {
				*calls = append(*calls, "remove:"+tag)
			}
		}
	}

	t.Run("unset_returns_nil_false", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			ctx  context.Context
		}{
			{name: "nil_ctx", ctx: nil},
			{name: "background_ctx", ctx: context.Background()},
		} {
			d, ok := DocumentDelegatorFromContext(tc.ctx)
			if ok || d != nil {
				t.Errorf("DocumentDelegatorFromContext(%s) = (%v, %v), want (nil, false)", tc.name, d != nil, ok)
			}
		}
	})

	t.Run("with_nil_ctx_returns_non_nil_context", func(t *testing.T) {
		var calls []string
		d := makeDelegator("scoped", &calls)
		ctx := WithDocumentDelegator(nil, d)
		if ctx == nil {
			t.Fatalf("WithDocumentDelegator(nil, d) returned nil context")
		}
		got, ok := DocumentDelegatorFromContext(ctx)
		if !ok || got == nil {
			t.Fatalf("DocumentDelegatorFromContext(ctx) = (%v, %v), want (non-nil, true)", got != nil, ok)
		}
		remove := got("click", ".btn", nil)
		remove()
		if len(calls) != 2 || calls[0] != "scoped:click:.btn" || calls[1] != "remove:scoped" {
			t.Errorf("calls = %v, want [scoped:click:.btn remove:scoped]", calls)
		}
	})

	t.Run("default_fallback_and_ctx_override", func(t *testing.T) {
		var calls []string
		SetDefaultDocumentDelegator(makeDelegator("default", &calls))
		t.Cleanup(func() { SetDefaultDocumentDelegator(nil) })

		// Fallback for nil ctx and plain ctx.
		d1, ok := DocumentDelegatorFromContext(nil)
		if !ok || d1 == nil {
			t.Fatalf("fallback on nil ctx failed: ok=%v", ok)
		}
		d1("input", "input", nil)()

		d2, ok := DocumentDelegatorFromContext(context.Background())
		if !ok || d2 == nil {
			t.Fatalf("fallback on background ctx failed: ok=%v", ok)
		}
		d2("change", "select", nil)()

		// Scoped ctx overrides default.
		scopedCtx := WithDocumentDelegator(context.Background(), makeDelegator("override", &calls))
		d3, ok := DocumentDelegatorFromContext(scopedCtx)
		if !ok || d3 == nil {
			t.Fatalf("scoped override failed: ok=%v", ok)
		}
		d3("submit", "form", nil)()

		// Nested nil delegator in ctx falls back to default (since d != nil check fails).
		nilOverrideCtx := WithDocumentDelegator(scopedCtx, nil)
		d4, ok := DocumentDelegatorFromContext(nilOverrideCtx)
		if !ok || d4 == nil {
			t.Fatalf("nil override fallback failed: ok=%v", ok)
		}
		d4("keydown", "body", nil)()

		// Clearing default makes fallback return (nil, false).
		SetDefaultDocumentDelegator(nil)
		if d, ok := DocumentDelegatorFromContext(nilOverrideCtx); ok || d != nil {
			t.Errorf("after SetDefaultDocumentDelegator(nil): got (%v, %v), want (nil, false)", d != nil, ok)
		}

		want := []string{
			"default:input:input", "remove:default",
			"default:change:select", "remove:default",
			"override:submit:form", "remove:override",
			"default:keydown:body", "remove:default",
		}
		if len(calls) != len(want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
		for i := range want {
			if calls[i] != want[i] {
				t.Errorf("calls[%d] = %q, want %q", i, calls[i], want[i])
			}
		}
	})
}

func TestUnitSecurityDocumentDelegatorConcurrent(t *testing.T) {
	SetDefaultDocumentDelegator(nil)
	t.Cleanup(func() { SetDefaultDocumentDelegator(nil) })

	const writers = 4
	const readers = 4
	const iters = 200
	var wg sync.WaitGroup

	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := DocumentDelegator(func(string, string, func(EventData, ElementHandle)) func() {
				return func() {}
			})
			for j := 0; j < iters; j++ {
				if j%2 == 0 {
					SetDefaultDocumentDelegator(d)
				} else {
					SetDefaultDocumentDelegator(nil)
				}
			}
		}()
	}

	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			for j := 0; j < iters; j++ {
				d, ok := DocumentDelegatorFromContext(ctx)
				if ok != (d != nil) {
					t.Errorf("inconsistent (d != nil)=%v and ok=%v", d != nil, ok)
					return
				}
				if ok {
					d("click", "a", nil)()
				}
			}
		}()
	}

	wg.Wait()
}
