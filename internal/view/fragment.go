package view

// FragmentDrops names what item is when it needs an element of its own, such as
// "a class", and returns "" for an item that works inside a fragment. A fragment
// draws no element, so an item with a name here has no effect in it.
func FragmentDrops(item Item) string {
	switch it := item.(type) {
	case Attr:
		return "the attribute " + it.Name
	case DynamicAttr:
		return "the attribute " + it.Name
	case DynamicBoolAttr:
		return "the attribute " + it.Name
	case BindValueItem, BindCheckedItem, BindSelectItem, BindFilesItem:
		return "a form binding"
	case StyleItem, DynamicStyleItem, DynamicCSSVarItem:
		return "a style"
	case ExternalClassItem:
		return "a class"
	case EventHandler:
		return "a listener for " + it.Event
	case RefBinding:
		return "a ref"
	case MountHook:
		return "an OnMount hook"
	case UnmountHook:
		return "an OnUnmount hook"
	}
	return ""
}
