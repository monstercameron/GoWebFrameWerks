//go:build js && wasm

package app

import (
	"context"
	"html"
	"sort"
	"strings"
	"syscall/js"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
)

// bugfixIssue21Node is one element of a fake document.head, reduced to the
// fields the head comparison needs.
type bugfixIssue21Node struct {
	tag   string
	attrs [][2]string
	text  string
}

// key returns a canonical, attribute-order-independent form of the node.
func (n bugfixIssue21Node) key() string {
	parts := make([]string, 0, len(n.attrs))
	for _, a := range n.attrs {
		parts = append(parts, a[0]+"="+a[1])
	}
	sort.Strings(parts)
	return n.tag + " " + strings.Join(parts, " ") + " |" + n.text
}

// bugfixIssue21ParseTag splits the body of a start tag into its name and attributes.
func bugfixIssue21ParseTag(body string) (string, [][2]string) {
	sp := strings.IndexByte(body, ' ')
	if sp < 0 {
		return body, nil
	}
	tag, rest := body[:sp], body[sp+1:]
	var attrs [][2]string
	for {
		rest = strings.TrimLeft(rest, " ")
		if rest == "" {
			return tag, attrs
		}
		name := rest
		val := ""
		if eq := strings.IndexAny(rest, "= "); eq >= 0 {
			name, rest = rest[:eq], rest[eq:]
		} else {
			rest = ""
		}
		if strings.HasPrefix(rest, "=") {
			rest = rest[2:]
			q := strings.IndexByte(rest, '"')
			val = html.UnescapeString(rest[:q])
			rest = rest[q+1:]
		}
		attrs = append(attrs, [2]string{name, val})
	}
}

// bugfixIssue21Parse reads the head HTML that SSR renders (RenderHTML output)
// into nodes. It handles only the markup head.Collector emits.
func bugfixIssue21Parse(s string) []bugfixIssue21Node {
	var out []bugfixIssue21Node
	for i := 0; i < len(s); {
		if s[i] != '<' {
			i++
			continue
		}
		end := strings.IndexByte(s[i:], '>')
		if end < 0 {
			break
		}
		tag, attrs := bugfixIssue21ParseTag(s[i+1 : i+end])
		i += end + 1
		n := bugfixIssue21Node{tag: tag, attrs: attrs}
		if tag == "title" || tag == "script" {
			closing := "</" + tag + ">"
			k := strings.Index(s[i:], closing)
			if k < 0 {
				break
			}
			n.text = s[i : i+k]
			if tag == "title" {
				n.text = html.UnescapeString(n.text)
			}
			i += k + len(closing)
		}
		out = append(out, n)
	}
	return out
}

// bugfixIssue21Keys returns the sorted canonical keys of nodes, so two heads
// compare equal regardless of node order.
func bugfixIssue21Keys(nodes []bugfixIssue21Node) string {
	keys := make([]string, 0, len(nodes))
	for _, n := range nodes {
		keys = append(keys, n.key())
	}
	sort.Strings(keys)
	return strings.Join(keys, "\n")
}

// bugfixIssue21SSR renders the head SSR would emit for the given directives.
func bugfixIssue21SSR(dirs ...view.HeadDirective) string {
	c := head.NewCollector()
	for _, d := range dirs {
		c.Add(d)
	}
	return c.RenderHTML()
}

// bugfixIssue21Shell returns the hand-written head of the document shell: a
// charset, a description meta the page does not own, and the boot title.
func bugfixIssue21Shell(bootTitle string) []bugfixIssue21Node {
	return []bugfixIssue21Node{
		{tag: "meta", attrs: [][2]string{{"charset", "utf-8"}}},
		{tag: "meta", attrs: [][2]string{{"name", "description"}, {"content", "shell"}}},
		{tag: "title", text: bootTitle},
	}
}

// bugfixIssue21Expected is the head SSR renders for a page on top of the shell:
// the shell minus its title when the page sets one, plus the page's SSR markup.
func bugfixIssue21Expected(ssr string, bootTitle string) []bugfixIssue21Node {
	shell := bugfixIssue21Shell(bootTitle)
	page := bugfixIssue21Parse(ssr)
	hasTitle := false
	for _, n := range page {
		if n.tag == "title" {
			hasTitle = true
		}
	}
	var out []bugfixIssue21Node
	for _, n := range shell {
		if n.tag == "title" && hasTitle {
			continue
		}
		out = append(out, n)
	}
	return append(out, page...)
}

// bugfixIssue21El is an element of the fake document.
type bugfixIssue21El struct {
	tag    string
	attrs  [][2]string
	kids   []*bugfixIssue21El
	js     js.Value
	parent js.Value
}

func (el *bugfixIssue21El) attr(name string) (string, bool) {
	for _, a := range el.attrs {
		if a[0] == name {
			return a[1], true
		}
	}
	return "", false
}

func (el *bugfixIssue21El) setAttr(name, val string) {
	for i := range el.attrs {
		if el.attrs[i][0] == name {
			el.attrs[i][1] = val
			return
		}
	}
	el.attrs = append(el.attrs, [2]string{name, val})
}

// bugfixIssue21DOM is a fake document whose head models the DOM closely enough
// for headManager: element creation, attribute get/set, appendChild and
// removeChild on head, querySelector(All) for the selectors the head code uses,
// and a document.title accessor that writes the head's title element.
type bugfixIssue21DOM struct {
	doc  js.Value
	head *bugfixIssue21El
	all  []*bugfixIssue21El
	fns  []js.Func
}

func bugfixIssue21NewDOM(t *testing.T) *bugfixIssue21DOM {
	t.Helper()
	d := &bugfixIssue21DOM{}
	t.Cleanup(func() {
		for _, f := range d.fns {
			f.Release()
		}
	})
	objCtor := js.Global().Get("Object")
	d.doc = objCtor.New()
	d.head = d.newEl("head")
	d.doc.Set("head", d.head.js)
	d.doc.Set("createElement", d.fn(func(args []js.Value) any {
		return d.newEl(args[0].String()).js
	}))
	d.doc.Set("querySelector", d.fn(func(args []js.Value) any {
		if m := d.query(args[0].String()); len(m) > 0 {
			return m[0].js
		}
		return js.Null()
	}))
	d.doc.Set("querySelectorAll", d.fn(func(args []js.Value) any {
		arr := js.Global().Get("Array").New()
		for _, el := range d.query(args[0].String()) {
			arr.Call("push", el.js)
		}
		return arr
	}))
	desc := objCtor.New()
	desc.Set("get", d.fn(func([]js.Value) any {
		if t := d.headChild("title"); t != nil {
			return t.js.Get("textContent").String()
		}
		return ""
	}))
	desc.Set("set", d.fn(func(args []js.Value) any {
		t := d.headChild("title")
		if t == nil {
			t = d.newEl("title")
			d.appendKid(d.head, t)
		}
		t.js.Set("textContent", args[0].String())
		return nil
	}))
	desc.Set("configurable", true)
	objCtor.Call("defineProperty", d.doc, "title", desc)
	return d
}

func (d *bugfixIssue21DOM) fn(f func(args []js.Value) any) js.Func {
	jf := js.FuncOf(func(_ js.Value, args []js.Value) any { return f(args) })
	d.fns = append(d.fns, jf)
	return jf
}

func (d *bugfixIssue21DOM) newEl(tag string) *bugfixIssue21El {
	el := &bugfixIssue21El{tag: tag, js: js.Global().Get("Object").New()}
	d.all = append(d.all, el)
	el.js.Set("textContent", "")
	el.js.Set("setAttribute", d.fn(func(args []js.Value) any {
		el.setAttr(args[0].String(), args[1].String())
		return nil
	}))
	el.js.Set("appendChild", d.fn(func(args []js.Value) any {
		if c := d.byJS(args[0]); c != nil {
			d.appendKid(el, c)
		}
		return args[0]
	}))
	el.js.Set("removeChild", d.fn(func(args []js.Value) any {
		if c := d.byJS(args[0]); c != nil {
			for i, k := range el.kids {
				if k == c {
					el.kids = append(el.kids[:i], el.kids[i+1:]...)
					break
				}
			}
			c.parent = js.Null()
		}
		return args[0]
	}))
	return el
}

func (d *bugfixIssue21DOM) appendKid(parent, child *bugfixIssue21El) {
	parent.kids = append(parent.kids, child)
	child.parent = parent.js
	child.js.Set("parentNode", parent.js)
}

func (d *bugfixIssue21DOM) byJS(v js.Value) *bugfixIssue21El {
	for _, el := range d.all {
		if el.js.Equal(v) {
			return el
		}
	}
	return nil
}

func (d *bugfixIssue21DOM) headChild(tag string) *bugfixIssue21El {
	for _, k := range d.head.kids {
		if k.tag == tag {
			return k
		}
	}
	return nil
}

// query supports the selector forms the head code uses: an optional tag, then
// [attr] or [attr="value"] or :not([attr]) compounds, optionally after "head ".
func (d *bugfixIssue21DOM) query(sel string) []*bugfixIssue21El {
	var out []*bugfixIssue21El
	for _, k := range d.head.kids {
		if bugfixIssue21Match(k, sel) {
			out = append(out, k)
		}
	}
	return out
}

func bugfixIssue21Match(el *bugfixIssue21El, sel string) bool {
	sel = strings.TrimPrefix(sel, "head ")
	i := strings.IndexAny(sel, "[:")
	if i < 0 {
		i = len(sel)
	}
	if tag := sel[:i]; tag != "" && tag != el.tag {
		return false
	}
	for i < len(sel) {
		neg := strings.HasPrefix(sel[i:], ":not(")
		if neg {
			i += len(":not(")
		}
		if sel[i] != '[' {
			return false
		}
		i++
		k := i
		for k < len(sel) && sel[k] != '=' && sel[k] != ']' {
			k++
		}
		name := sel[i:k]
		want, hasVal := "", false
		if k < len(sel) && sel[k] == '=' {
			hasVal = true
			k += 2
			var b strings.Builder
			for ; sel[k] != '"'; k++ {
				if sel[k] == '\\' {
					k++
				}
				b.WriteByte(sel[k])
			}
			want = b.String()
			k++
		}
		k++
		if neg {
			k++
		}
		i = k
		v, ok := el.attr(name)
		if neg {
			if ok {
				return false
			}
			continue
		}
		if !ok || (hasVal && v != want) {
			return false
		}
	}
	return true
}

// bugfixIssue21Add creates an element with the given node's attributes and
// text and appends it to head, as a hand-written or SSR-rendered head would be.
func (d *bugfixIssue21DOM) add(n bugfixIssue21Node) {
	el := d.newEl(n.tag)
	el.attrs = append(el.attrs, n.attrs...)
	if n.text != "" {
		el.js.Set("textContent", n.text)
	}
	d.appendKid(d.head, el)
}

func (d *bugfixIssue21DOM) snapshot() []bugfixIssue21Node {
	var out []bugfixIssue21Node
	for _, k := range d.head.kids {
		n := bugfixIssue21Node{tag: k.tag, attrs: k.attrs}
		if k.tag == "title" || k.tag == "script" {
			n.text = k.js.Get("textContent").String()
		}
		out = append(out, n)
	}
	return out
}

func bugfixIssue21MetaPageA() []view.HeadDirective {
	return []view.HeadDirective{
		head.Meta("description", "a").(view.HeadDirective),
	}
}

func bugfixIssue21MetaPageB() []view.HeadDirective {
	return []view.HeadDirective{
		head.Meta("description", "b").(view.HeadDirective),
	}
}

func bugfixIssue21MetaPageNone() []view.HeadDirective {
	return []view.HeadDirective{
		head.Property("og:title", "c").(view.HeadDirective),
	}
}

// bugfixIssue21MetaShellDOM builds a head whose description meta is hand
// written by the document shell (no data-fw-head), as in a static index.html.
func bugfixIssue21MetaShellDOM(t *testing.T) *bugfixIssue21DOM {
	d := bugfixIssue21NewDOM(t)
	d.add(bugfixIssue21Node{tag: "meta", attrs: [][2]string{{"charset", "utf-8"}}})
	d.add(bugfixIssue21Node{tag: "meta", attrs: [][2]string{{"name", "description"}, {"content", "shell"}}})
	d.add(bugfixIssue21Node{tag: "title", text: "Boot App"})
	return d
}

// TestBugfixIssue21MetaShellNotAdopted navigates from a page to another. The
// shell's own description meta must keep its content, and the page's managed
// meta must match SSR for the target page.
func TestBugfixIssue21MetaShellNotAdopted(t *testing.T) {
	const bootTitle = "Boot App"
	tests := []struct {
		name string
		from []view.HeadDirective
		to   []view.HeadDirective
	}{
		{name: "page with description to page with other description", from: bugfixIssue21MetaPageA(), to: bugfixIssue21MetaPageB()},
		{name: "page with description to page without one", from: bugfixIssue21MetaPageA(), to: bugfixIssue21MetaPageNone()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := bugfixIssue21MetaShellDOM(t)
			ctx := context.Background()
			hm := newHeadManager(&jsGlobals{doc: d.doc})
			for _, dir := range tc.from {
				hm.apply(ctx, dir)
			}
			hm.reset()
			for _, dir := range tc.to {
				hm.apply(ctx, dir)
			}
			got := bugfixIssue21Keys(d.snapshot())
			want := bugfixIssue21Keys(bugfixIssue21Expected(bugfixIssue21SSR(tc.to...), bootTitle))
			if got != want {
				t.Fatalf("head after navigation:\ngot:\n%s\nwant (SSR of target page on the shell):\n%s", got, want)
			}
		})
	}
}

// TestBugfixIssue21MetaShellKeptOnHydrate applies a page's directives over its
// SSR markup with the shell meta present. The shell meta must not be rewritten
// and no second managed meta may be added.
func TestBugfixIssue21MetaShellKeptOnHydrate(t *testing.T) {
	d := bugfixIssue21NewDOM(t)
	shell := bugfixIssue21Shell("")
	for _, n := range shell[:2] {
		d.add(n)
	}
	for _, n := range bugfixIssue21Parse(bugfixIssue21SSR(bugfixIssue21MetaPageA()...)) {
		d.add(n)
	}
	before := bugfixIssue21Keys(d.snapshot())
	hm := newHeadManager(&jsGlobals{doc: d.doc})
	for _, dir := range bugfixIssue21MetaPageA() {
		hm.apply(context.Background(), dir)
	}
	got := bugfixIssue21Keys(d.snapshot())
	if got != before {
		t.Fatalf("head after hydrate apply:\ngot:\n%s\nwant (unchanged SSR head):\n%s", got, before)
	}
}
