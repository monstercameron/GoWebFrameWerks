//go:build fwdev

package h

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/devhook"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// warnDuplicateIDs reports, once per element, an element that receives two id
// attributes. The renderers keep the later id, so the earlier one is dropped
// without an error. A headless menu trigger is the usual cause: set
// a11y.MenuOptions.TriggerID so the menu's aria-labelledby follows the id.
func warnDuplicateIDs(tag string, items []Item) {
	first, last := "", ""
	count := 0
	var visit func(list []Item)
	visit = func(list []Item) {
		for _, it := range list {
			switch v := it.(type) {
			case view.ItemGroup:
				visit(v.Items)
			case view.Attr:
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
	devhook.Warn("h: <" + tag + "> sets id \"" + first + "\" and id \"" + last +
		"\"; the later id wins. For a headless menu trigger, set MenuOptions.TriggerID to the id you want.")
}
