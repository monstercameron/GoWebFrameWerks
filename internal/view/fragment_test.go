package view

import "testing"

func TestFragmentDrops(t *testing.T) {
	cases := []struct {
		name string
		item Item
		want string
	}{
		{"attribute", Attr{Name: "id"}, "the attribute id"},
		{"bound attribute", DynamicAttr{Name: "title"}, "the attribute title"},
		{"bound boolean attribute", DynamicBoolAttr{Name: "hidden"}, "the attribute hidden"},
		{"value binding", BindValueItem{}, "a form binding"},
		{"checked binding", BindCheckedItem{}, "a form binding"},
		{"select binding", BindSelectItem{}, "a form binding"},
		{"files binding", BindFilesItem{}, "a form binding"},
		{"style", StaticStyle{}, "a style"},
		{"bound style", DynamicStyleItem{}, "a style"},
		{"bound custom property", DynamicCSSVarItem{}, "a style"},
		{"class", ExternalClassItem{}, "a class"},
		{"element listener", EventHandler{Event: "click"}, "a listener for click"},
		{"ref", RefBinding{}, "a ref"},
		{"mount hook", MountHook{}, "an OnMount hook"},
		{"unmount hook", UnmountHook{}, "an OnUnmount hook"},
		{"document listener", GlobalEventHandler{Target: "document"}, ""},
		{"text", TextNode{}, ""},
		{"no item", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FragmentDrops(tc.item); got != tc.want {
				t.Errorf("FragmentDrops = %q, want %q", got, tc.want)
			}
		})
	}
}
