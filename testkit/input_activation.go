//go:build !js || !wasm

package testkit

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// isCheckedLocked reports the checked state TestEl.Checked reports for n.
func isCheckedLocked(n *domNode) bool {
	return n.checked || n.bools["checked"]
}

// setCheckedLocked writes the checked state on both fields Checked reads.
func setCheckedLocked(n *domNode, on bool) {
	n.checked = on
	if on {
		if n.bools == nil {
			n.bools = make(map[string]bool)
		}
		n.bools["checked"] = true
	} else {
		delete(n.bools, "checked")
	}
}

// checkableKind returns "checkbox" or "radio" for a checkable input, or "".
func checkableKind(n *domNode) string {
	if n.tag != "input" {
		return ""
	}
	switch typ := strings.ToLower(n.attrs["type"]); typ {
	case "checkbox", "radio":
		return typ
	}
	return ""
}

// textEntry reports whether typing and clearing apply to n: a textarea or an
// input whose type accepts text, as in the DOM value property.
func textEntry(n *domNode) bool {
	switch n.tag {
	case "textarea":
		return true
	case "input":
		switch strings.ToLower(n.attrs["type"]) {
		case "", "text", "search", "url", "tel", "email", "password", "number", "date", "datetime-local", "month", "week", "time":
			return true
		}
	}
	return false
}

// labelable reports whether an element is a labelable control.
func labelable(n *domNode) bool {
	switch n.tag {
	case "input":
		return !strings.EqualFold(n.attrs["type"], "hidden")
	case "select", "textarea", "button":
		return true
	}
	return false
}

// labelTargetLocked returns the control a click on n activates through an
// enclosing <label>, or nil. A click on a labelable control itself activates
// that control, not its label. The caller holds d.mu.
func (d *TestDOM) labelTargetLocked(n *domNode) *domNode {
	if labelable(n) {
		return nil
	}
	var label *domNode
	for p := n; p != nil; p = p.parent {
		if p.kind == kindElement && p.tag == "label" {
			label = p
			break
		}
	}
	if label == nil {
		return nil
	}
	if id := label.attrs["for"]; id != "" {
		return findNodeDFS(d.root, func(m *domNode) bool {
			return m.kind == kindElement && m.attrs["id"] == id && labelable(m)
		})
	}
	return findNodeDFS(label, func(m *domNode) bool {
		return m != label && m.kind == kindElement && labelable(m)
	})
}

// preActivateLocked applies a checkbox flip or radio selection before the
// click handlers run, as the browser's activation behaviour does, and returns
// the previous states so a prevented click can restore them. It also reports
// whether the activation changes the control, which decides the change event.
// The caller holds d.mu for writing.
func (d *TestDOM) preActivateLocked(n *domNode, kind string) (restore func(), changed bool) {
	type prev struct {
		node *domNode
		on   bool
	}
	var saved []prev
	set := func(m *domNode, on bool) {
		saved = append(saved, prev{m, isCheckedLocked(m)})
		setCheckedLocked(m, on)
	}
	if kind == "checkbox" {
		set(n, !isCheckedLocked(n))
		changed = true
	} else {
		changed = !isCheckedLocked(n)
		if changed {
			set(n, true)
			for _, m := range d.radioGroupLocked(n) {
				if isCheckedLocked(m) {
					set(m, false)
				}
			}
		}
	}
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		for i := len(saved) - 1; i >= 0; i-- {
			setCheckedLocked(saved[i].node, saved[i].on)
		}
	}, changed
}

// radioGroupLocked returns the other radios in n's group: same name and same form owner,
// with n excluded. It returns nil for an unnamed radio, which is its own group. The caller
// holds d.mu.
func (d *TestDOM) radioGroupLocked(n *domNode) []*domNode {
	name := n.attrs["name"]
	if name == "" {
		return nil
	}
	owner := d.ownerFormLocked(n)
	var group []*domNode
	collectNodesDFS(d.root, func(m *domNode) bool {
		return m != n && m.kind == kindElement && m.tag == "input" &&
			strings.EqualFold(m.attrs["type"], "radio") && m.attrs["name"] == name &&
			d.ownerFormLocked(m) == owner
	}, &group)
	return group
}

// radioSiblingBindsLocked returns the bound checked items of the group's radios. A browser
// unchecks those radios when n is selected, and Click and Check write false through them.
// The caller holds d.mu.
func (d *TestDOM) radioSiblingBindsLocked(n *domNode) []*view.BindCheckedItem {
	var binds []*view.BindCheckedItem
	for _, m := range d.radioGroupLocked(n) {
		if m.bindChk != nil && m.bindChk.Write != nil {
			binds = append(binds, m.bindChk)
		}
	}
	return binds
}

// activateCheckable runs the post-dispatch half of a checkbox or radio click
// that was not prevented: the bound writes and the change event.
func (e *TestEl) activateCheckable(n *domNode, chkBind *view.BindCheckedItem, now bool) {
	if chkBind != nil && chkBind.Write != nil {
		chkBind.Write(now)
	}
	e.dispatchEvent("change", view.EventData{Checked: now})
}
