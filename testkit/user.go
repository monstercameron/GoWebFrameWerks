//go:build !js || !wasm

package testkit

import (
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// Env returns the owning *Env for this TestDOM.
func (d *TestDOM) Env() *Env {
	if d == nil {
		return nil
	}
	return d.env
}

func (e *Env) registeredDOMs() []*TestDOM {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.doms) == 0 {
		return nil
	}
	out := make([]*TestDOM, len(e.doms))
	copy(out, e.doms)
	return out
}

func (e *Env) activeDOM() *TestDOM {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.doms) == 0 {
		return nil
	}
	return e.doms[len(e.doms)-1]
}

// UserEvent simulates realistic browser user interactions (focus transitions,
// key sequences, typing, clearing, clicking, and tabbing) on a headless TestDOM.
type UserEvent struct {
	env *Env
}

// NewUser creates a UserEvent helper bound to env.
func NewUser(env *Env) *UserEvent {
	return &UserEvent{env: env}
}

func (u *UserEvent) helper() {
	if u != nil && u.env != nil && u.env.t != nil {
		u.env.t.Helper()
	}
}

func (u *UserEvent) flushDOM(dom *TestDOM) {
	if dom != nil {
		dom.Flush()
		return
	}
	if u != nil && u.env != nil {
		u.env.Flush()
	}
}

func parseTabIndex(n *domNode) (idx int, ok bool) {
	raw, exists := n.attrs["tabindex"]
	if !exists {
		return 0, false
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	return v, true
}

func isNativelyTabbable(n *domNode) bool {
	switch n.tag {
	case "button", "select", "textarea", "summary":
		return true
	case "input":
		return strings.ToLower(n.attrs["type"]) != "hidden"
	case "a":
		_, hasHref := n.attrs["href"]
		return hasHref
	default:
		if ce, ok := n.attrs["contenteditable"]; ok && ce != "false" {
			return true
		}
		return false
	}
}

func isTabbableNode(n *domNode) bool {
	if n == nil || n.kind != kindElement {
		return false
	}
	if n.bools["disabled"] {
		return false
	}
	if n.tag == "input" && strings.ToLower(n.attrs["type"]) == "hidden" {
		return false
	}
	if ti, hasTI := parseTabIndex(n); hasTI {
		return ti >= 0
	}
	return isNativelyTabbable(n)
}

func isFocusableNode(n *domNode) bool {
	if n == nil || n.kind != kindElement {
		return false
	}
	if n.bools["disabled"] {
		return false
	}
	if n.tag == "input" && strings.ToLower(n.attrs["type"]) == "hidden" {
		return false
	}
	if _, hasTI := parseTabIndex(n); hasTI {
		return true
	}
	return isNativelyTabbable(n)
}

func (u *UserEvent) focusNode(dom *TestDOM, target *domNode) {
	if dom == nil {
		return
	}
	dom.mu.Lock()
	prev := dom.focused
	if prev == target {
		dom.mu.Unlock()
		return
	}
	dom.focused = target
	dom.mu.Unlock()

	if prev != nil {
		prevEl := &TestEl{t: dom.t, dom: dom, node: prev, desc: prev.tag}
		prevEl.dispatchEvent("blur", view.EventData{Type: "blur"})
		prevEl.dispatchEvent("focusout", view.EventData{Type: "focusout"})
	}
	if target != nil {
		nextEl := &TestEl{t: dom.t, dom: dom, node: target, desc: target.tag}
		nextEl.dispatchEvent("focus", view.EventData{Type: "focus"})
		nextEl.dispatchEvent("focusin", view.EventData{Type: "focusin"})
	}
}

// Click focuses el if it is focusable, dispatches a click event (including
// checkbox toggling and form submission via TestEl.Click), and flushes updates.
func (u *UserEvent) Click(el *TestEl) {
	u.helper()
	if el == nil {
		return
	}
	el.mustExist("UserEvent.Click")
	if el.node == nil || el.dom == nil {
		return
	}

	el.dom.mu.RLock()
	disabled := el.node.bools["disabled"]
	focusable := isFocusableNode(el.node)
	el.dom.mu.RUnlock()

	if disabled {
		return
	}
	if focusable {
		u.focusNode(el.dom, el.node)
	}
	el.Click()
}

// Type focuses el, appends text one rune at a time (updating value, invoking
// BindValueItem.Write, and dispatching keydown + input + keyup per rune), and
// flushes reactive updates cleanly.
func (u *UserEvent) Type(el *TestEl, text string) {
	u.helper()
	if el == nil {
		return
	}
	el.mustExist("UserEvent.Type")
	if el.node == nil || el.dom == nil {
		return
	}

	el.dom.mu.RLock()
	disabled := disabledLocked(el.node)
	readonly := hasFlagLocked(el.node, "readonly")
	editable := textEntry(el.node)
	el.dom.mu.RUnlock()

	if disabled || !editable {
		return
	}

	u.focusNode(el.dom, el.node)

	for _, r := range text {
		key := string(r)
		prevented := el.dispatchEvent("keydown", view.EventData{
			Type: "keydown",
			Key:  key,
		})
		if !prevented && !readonly {
			el.dom.mu.Lock()
			cur := controlValueLocked(el.node)
			next := cur + key
			el.node.value = next
			el.node.hasValue = true
			el.node.selSet = false
			bv := el.node.bindVal
			el.dom.mu.Unlock()

			if bv != nil && bv.Write != nil {
				bv.Write(next)
			}
			el.dispatchEvent("input", view.EventData{
				Type:      "input",
				Value:     next,
				DataText:  key,
				InputData: key, InputType: "insertText",
			})
		}
		el.dispatchEvent("keyup", view.EventData{
			Type: "keyup",
			Key:  key,
		})
		u.flushDOM(el.dom)
	}
	u.flushDOM(el.dom)
}

// Clear focuses el, clears its value, invokes BindValueItem/BindSelectItem
// Write if bound, dispatches input + change events, and flushes updates.
func (u *UserEvent) Clear(el *TestEl) {
	u.helper()
	if el == nil {
		return
	}
	el.mustExist("UserEvent.Clear")
	if el.node == nil || el.dom == nil {
		return
	}

	el.dom.mu.RLock()
	disabled := disabledLocked(el.node)
	readonly := hasFlagLocked(el.node, "readonly")
	clearable := textEntry(el.node) || el.node.tag == "select"
	el.dom.mu.RUnlock()
	if disabled || readonly || !clearable {
		return
	}

	u.focusNode(el.dom, el.node)

	el.dom.mu.Lock()
	el.node.value = ""
	el.node.hasValue = true
	el.node.selSet = false
	bv := el.node.bindVal
	bs := el.node.bindSel
	el.dom.mu.Unlock()

	if bv != nil && bv.Write != nil {
		bv.Write("")
	}
	if bs != nil && bs.Write != nil {
		bs.Write("")
	}
	el.dispatchEvent("input", view.EventData{Type: "input", Value: ""})
	el.dispatchEvent("change", view.EventData{Type: "change", Value: ""})
	u.flushDOM(el.dom)
}

// Press dispatches keydown followed by keyup for key on el and flushes updates.
func (u *UserEvent) Press(el *TestEl, key string) {
	u.helper()
	if el == nil {
		return
	}
	el.mustExist("UserEvent.Press")
	if el.node == nil || el.dom == nil {
		return
	}
	el.dom.mu.RLock()
	disabled := disabledLocked(el.node)
	el.dom.mu.RUnlock()
	if disabled {
		return
	}

	u.focusNode(el.dom, el.node)
	el.dispatchEvent("keydown", view.EventData{Type: "keydown", Key: key})
	el.dispatchEvent("keyup", view.EventData{Type: "keyup", Key: key})
	u.flushDOM(el.dom)
}

// Tab advances focus to the next tabbable element in DOM order, wrapping around
// from the last element back to the first. It fires keydown("Tab") on the
// previously focused element (respecting PreventDefault), blur/focusout,
// focus/focusin, and keyup("Tab") on the newly focused element.
func (u *UserEvent) Tab() {
	u.helper()
	if u == nil || u.env == nil {
		return
	}
	dom := u.env.activeDOM()
	if dom == nil {
		return
	}

	dom.mu.RLock()
	var tabbable []*domNode
	collectNodesDFS(dom.root, isTabbableNode, &tabbable)
	cur := dom.focused
	dom.mu.RUnlock()

	if len(tabbable) == 0 {
		return
	}

	if cur != nil {
		curEl := &TestEl{t: dom.t, dom: dom, node: cur, desc: cur.tag}
		if curEl.dispatchEvent("keydown", view.EventData{Type: "keydown", Key: "Tab"}) {
			u.flushDOM(dom)
			return
		}
	}

	nextIdx := 0
	if cur != nil {
		for i, n := range tabbable {
			if n == cur {
				nextIdx = (i + 1) % len(tabbable)
				break
			}
		}
	}
	next := tabbable[nextIdx]
	u.focusNode(dom, next)

	nextEl := &TestEl{t: dom.t, dom: dom, node: next, desc: next.tag}
	nextEl.dispatchEvent("keyup", view.EventData{Type: "keyup", Key: "Tab"})
	u.flushDOM(dom)
}

func tryFindInEnv(env *Env, timeout time.Duration, query func(*TestDOM) *TestEl) (*TestEl, bool) {
	if env == nil {
		return nil, false
	}
	deadline := time.Now().Add(timeout)
	for {
		env.flushWithin(min(drawWaitLimit, max(time.Until(deadline), time.Millisecond)))
		doms := env.registeredDOMs()
		for i := len(doms) - 1; i >= 0; i-- {
			if el := query(doms[i]); el.Exists() {
				return el, true
			}
		}
		if !time.Now().Before(deadline) {
			return nil, false
		}
		rem := time.Until(deadline)
		if rem > time.Millisecond {
			rem = time.Millisecond
		}
		time.Sleep(rem)
	}
}

func dumpEnvDOM(env *Env) string {
	if env == nil {
		return "(nil Env)"
	}
	dom := env.activeDOM()
	if dom == nil {
		return "(no mounted DOM)"
	}
	return dom.HTML()
}

// TryFindByRole polls env every 1ms (flushing reactive updates each tick) until
// an element matching role and optional name appears or timeout expires.
func TryFindByRole(env *Env, role, name string, timeout time.Duration) (*TestEl, bool) {
	if env != nil && env.t != nil {
		env.t.Helper()
	}
	return tryFindInEnv(env, timeout, func(d *TestDOM) *TestEl {
		return d.ByRole(role, name)
	})
}

// FindByRole polls env until an element matching role and optional name appears
// or fails the test with a DOM dump on timeout.
func FindByRole(env *Env, role, name string, timeout time.Duration) *TestEl {
	if env != nil && env.t != nil {
		env.t.Helper()
	}
	if el, ok := TryFindByRole(env, role, name, timeout); ok {
		return el
	}
	if env != nil && env.t != nil {
		env.t.Fatalf("testkit: FindByRole(%q, %q) timed out after %v\nDOM:\n%s", role, name, timeout, dumpEnvDOM(env))
	}
	return &TestEl{desc: "role=" + role}
}

// TryFindByText polls env every 1ms (flushing reactive updates each tick) until
// an element matching text appears or timeout expires.
func TryFindByText(env *Env, text string, timeout time.Duration) (*TestEl, bool) {
	if env != nil && env.t != nil {
		env.t.Helper()
	}
	return tryFindInEnv(env, timeout, func(d *TestDOM) *TestEl {
		return d.ByText(text)
	})
}

// FindByText polls env until an element matching text appears or fails the test
// with a DOM dump on timeout.
func FindByText(env *Env, text string, timeout time.Duration) *TestEl {
	if env != nil && env.t != nil {
		env.t.Helper()
	}
	if el, ok := TryFindByText(env, text, timeout); ok {
		return el
	}
	if env != nil && env.t != nil {
		env.t.Fatalf("testkit: FindByText(%q) timed out after %v\nDOM:\n%s", text, timeout, dumpEnvDOM(env))
	}
	return &TestEl{desc: "text=" + text}
}

// TryFindByTestID polls env every 1ms (flushing reactive updates each tick)
// until an element with data-testid=id appears or timeout expires.
func TryFindByTestID(env *Env, id string, timeout time.Duration) (*TestEl, bool) {
	if env != nil && env.t != nil {
		env.t.Helper()
	}
	return tryFindInEnv(env, timeout, func(d *TestDOM) *TestEl {
		return d.ByTestID(id)
	})
}

// FindByTestID polls env until an element with data-testid=id appears or fails
// the test with a DOM dump on timeout.
func FindByTestID(env *Env, id string, timeout time.Duration) *TestEl {
	if env != nil && env.t != nil {
		env.t.Helper()
	}
	if el, ok := TryFindByTestID(env, id, timeout); ok {
		return el
	}
	if env != nil && env.t != nil {
		env.t.Fatalf("testkit: FindByTestID(%q) timed out after %v\nDOM:\n%s", id, timeout, dumpEnvDOM(env))
	}
	return &TestEl{desc: "data-testid=" + id}
}

// TryFindByRole delegates to TryFindByRole using u's Env.
func (u *UserEvent) TryFindByRole(role, name string, timeout time.Duration) (*TestEl, bool) {
	u.helper()
	return TryFindByRole(u.env, role, name, timeout)
}

// FindByRole delegates to FindByRole using u's Env.
func (u *UserEvent) FindByRole(role, name string, timeout time.Duration) *TestEl {
	u.helper()
	return FindByRole(u.env, role, name, timeout)
}

// TryFindByText delegates to TryFindByText using u's Env.
func (u *UserEvent) TryFindByText(text string, timeout time.Duration) (*TestEl, bool) {
	u.helper()
	return TryFindByText(u.env, text, timeout)
}

// FindByText delegates to FindByText using u's Env.
func (u *UserEvent) FindByText(text string, timeout time.Duration) *TestEl {
	u.helper()
	return FindByText(u.env, text, timeout)
}

// TryFindByTestID delegates to TryFindByTestID using u's Env.
func (u *UserEvent) TryFindByTestID(id string, timeout time.Duration) (*TestEl, bool) {
	u.helper()
	return TryFindByTestID(u.env, id, timeout)
}

// FindByTestID delegates to FindByTestID using u's Env.
func (u *UserEvent) FindByTestID(id string, timeout time.Duration) *TestEl {
	u.helper()
	return FindByTestID(u.env, id, timeout)
}
