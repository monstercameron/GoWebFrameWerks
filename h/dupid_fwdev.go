//go:build fwdev

package h

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// warnDuplicateIDs reports, once per element, an element that receives two id
// attributes. The renderers keep the later id, so the earlier one is dropped
// without an error. A headless menu trigger, menubar or toolbar is the usual
// cause; the message names the a11y option (MenuOptions.TriggerID,
// MenubarOptions.ID or ToolbarOptions.ID) chosen from the element's role.
func warnDuplicateIDs(tag string, items []Item) {
	first, last, role := "", "", ""
	count := 0
	var visit func(list []Item)
	visit = func(list []Item) {
		for _, it := range list {
			switch v := it.(type) {
			case view.ItemGroup:
				visit(v.Items)
			case view.Attr:
				if v.Set && v.Name == "role" {
					role = v.Value
				}
				if !v.Set || v.Name != "id" {
					continue
				}
				if count == 0 {
					first = v.Value
				}
				last = v.Value
				count++
			}
		}
	}
	visit(items)
	if count < 2 {
		return
	}
	hint := "For a headless menu trigger, set MenuOptions.TriggerID to the id you want."
	switch role {
	case "menubar":
		hint = "For a headless menubar, set MenubarOptions.ID to the id you want."
	case "toolbar":
		hint = "For a headless toolbar, set ToolbarOptions.ID to the id you want."
	}
	devhook.Warn("h: <" + tag + "> sets id \"" + first + "\" and id \"" + last +
		"\"; the later id wins. " + hint)
}
