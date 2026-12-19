//go:build !js || !wasm

package testkit

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// emailPattern is the HTML living standard's valid email address production
// (the type=email rule), with the backtick written out of the raw string.
var emailPattern = regexp.MustCompile("^[a-zA-Z0-9.!#$%&'*+/=?^_\x60{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$")

// submitButtonOf returns the element a click on n activates when that
// activation submits a form: the nearest ancestor-or-self <button> of type
// submit (the default) or <input type=submit|image>. A click on an icon inside
// a button therefore activates the button, as in a browser.
func submitButtonOf(n *domNode) *domNode {
	for cur := n; cur != nil; cur = cur.parent {
		if cur.kind != kindElement {
			continue
		}
		switch cur.tag {
		case "button":
			if typ := strings.ToLower(cur.attrs["type"]); typ == "" || typ == "submit" {
				return cur
			}
			return nil
		case "input":
			switch strings.ToLower(cur.attrs["type"]) {
			case "submit", "image":
				return cur
			}
			return nil
		}
	}
	return nil
}

// ownerFormLocked returns the form a form-associated element belongs to: the
// form named by its form attribute anywhere in the tree, otherwise the nearest
// ancestor form. The caller holds d.mu.
func (d *TestDOM) ownerFormLocked(n *domNode) *domNode {
	if id := n.attrs["form"]; id != "" {
		return findNodeDFS(d.root, func(f *domNode) bool {
			return f.kind == kindElement && f.tag == "form" && f.attrs["id"] == id
		})
	}
	for p := n.parent; p != nil; p = p.parent {
		if p.kind == kindElement && p.tag == "form" {
			return p
		}
	}
	return nil
}

// hasFlagLocked reports whether a boolean attribute is present on n.
func hasFlagLocked(n *domNode, name string) bool {
	_, ok := n.attrs[name]
	return ok || n.bools[name]
}

// disabledLocked reports whether n is disabled: by its own disabled attribute,
// or, for a form-associated element, by a disabled <fieldset> ancestor. Other
// elements inside a disabled fieldset still receive events. The caller holds d.mu.
func disabledLocked(n *domNode) bool {
	if hasFlagLocked(n, "disabled") {
		return true
	}
	switch n.tag {
	case "button", "input", "select", "textarea", "fieldset":
	default:
		return false
	}
	for p := n.parent; p != nil; p = p.parent {
		if p.kind == kindElement && p.tag == "fieldset" && hasFlagLocked(p, "disabled") {
			return true
		}
	}
	return false
}

// controlBarredLocked reports whether a control is barred from constraint
// validation, so it can never make a form invalid. The caller holds d.mu.
func controlBarredLocked(n *domNode) bool {
	switch n.tag {
	case "input":
		switch strings.ToLower(n.attrs["type"]) {
		case "hidden", "reset", "button", "submit", "image":
			return true
		}
		if hasFlagLocked(n, "readonly") {
			return true
		}
	case "textarea":
		if hasFlagLocked(n, "readonly") {
			return true
		}
	case "select":
	default:
		return true
	}
	if disabledLocked(n) {
		return true
	}
	for p := n.parent; p != nil; p = p.parent {
		if p.kind == kindElement && p.tag == "datalist" {
			return true
		}
	}
	return false
}

// controlValueLocked is the value TestEl.Value reports for n.
func controlValueLocked(n *domNode) string {
	if n.hasValue {
		return n.value
	}
	return n.attrs["value"]
}

// radioGroupCheckedLocked reports whether any radio in n's group (same name,
// same form owner) is checked. A radio without a name is its own group.
func (d *TestDOM) radioGroupCheckedLocked(n *domNode) bool {
	if n.checked || n.bools["checked"] {
		return true
	}
	name := n.attrs["name"]
	if name == "" {
		return false
	}
	owner := d.ownerFormLocked(n)
	var group []*domNode
	collectNodesDFS(d.root, func(m *domNode) bool {
		return m.kind == kindElement && m.tag == "input" &&
			strings.EqualFold(m.attrs["type"], "radio") && m.attrs["name"] == name &&
			d.ownerFormLocked(m) == owner
	}, &group)
	for _, m := range group {
		if m.checked || m.bools["checked"] {
			return true
		}
	}
	return false
}

// controlInvalidLocked reports whether a constraint-validation-eligible control
// fails one of the rules the fake DOM models: required, pattern, type=email,
// type=url, type=number min/max and minlength/maxlength. The caller holds
// d.mu. A <select> whose value the test has not set is treated as valid,
// because the fake DOM does not track its default selection.
func (d *TestDOM) controlInvalidLocked(n *domNode) bool {
	typ := strings.ToLower(n.attrs["type"])
	required := hasFlagLocked(n, "required")

	if n.tag == "input" && typ == "checkbox" {
		return required && !(n.checked || n.bools["checked"])
	}
	if n.tag == "input" && typ == "radio" {
		return required && !d.radioGroupCheckedLocked(n)
	}
	val := controlValueLocked(n)
	if n.tag == "select" && !n.hasValue {
		return false
	}
	if val == "" {
		return required
	}

	if n.tag == "input" {
		if p, ok := n.attrs["pattern"]; ok {
			if re, err := regexp.Compile("^(?:" + p + ")$"); err == nil && !re.MatchString(val) {
				return true
			}
		}
	}
	switch typ {
	case "email":
		if !emailPattern.MatchString(val) {
			return true
		}
	case "url":
		if u, err := url.Parse(val); err != nil || u.Scheme == "" {
			return true
		}
	case "number":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return true
		}
		if lo, ok := parseNumAttr(n, "min"); ok && f < lo {
			return true
		}
		if hi, ok := parseNumAttr(n, "max"); ok && f > hi {
			return true
		}
	}
	if n.tag == "input" || n.tag == "textarea" {
		length := len(utf16.Encode([]rune(val)))
		if lo, ok := parseNumAttr(n, "minlength"); ok && float64(length) < lo {
			return true
		}
		if hi, ok := parseNumAttr(n, "maxlength"); ok && float64(length) > hi {
			return true
		}
	}
	return false
}

func parseNumAttr(n *domNode, name string) (float64, bool) {
	raw, ok := n.attrs[name]
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	return f, err == nil
}

// submitForm runs the browser's form submission for form, reached by
// activating submitter (nil for a programmatic requestSubmit). Unless novalidate
// or formnovalidate applies, every eligible control that fails constraint
// validation gets a non-bubbling invalid event and the form is not submitted;
// otherwise submit is dispatched on the form.
func (d *TestDOM) submitForm(form, submitter *domNode) {
	var invalid []*domNode
	d.mu.RLock()
	noValidate := hasFlagLocked(form, "novalidate") ||
		(submitter != nil && hasFlagLocked(submitter, "formnovalidate"))
	if !noValidate {
		collectNodesDFS(d.root, func(n *domNode) bool {
			if n.kind != kindElement || d.ownerFormLocked(n) != form {
				return false
			}
			switch n.tag {
			case "input", "select", "textarea":
				return !controlBarredLocked(n) && d.controlInvalidLocked(n)
			}
			return false
		}, &invalid)
	}
	d.mu.RUnlock()

	if len(invalid) > 0 {
		for _, c := range invalid {
			(&TestEl{t: d.t, dom: d, node: c, desc: "invalid"}).dispatchEvent("invalid", view.EventData{})
		}
		return
	}
	(&TestEl{t: d.t, dom: d, node: form, desc: "form"}).dispatchEvent("submit", view.EventData{})
}
