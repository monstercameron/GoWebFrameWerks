//go:build !js || !wasm

package app

import (
	"context"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

type renderedAttr struct {
	name    string
	value   string
	isBool  bool
	present bool
}

func isValidHTMLTag(tag string) bool {
	if len(tag) == 0 {
		return false
	}
	c0 := tag[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z')) {
		return false
	}
	for i := 1; i < len(tag); i++ {
		c := tag[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func isValidHTMLAttrName(name string) bool {
	if len(name) == 0 {
		return false
	}
	c0 := name[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || c0 == '_' || c0 == ':') {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == ':' || c == '-') {
			return false
		}
	}
	return true
}

func containsBindTextOrInt(node view.Node) bool {
	switch n := node.(type) {
	case *view.BindTextNode:
		return n != nil
	case *view.BindIntNode:
		return n != nil
	case *view.CondNode:
		return n != nil
	case *view.SwitchNode:
		return n != nil
	case *view.ForNode:
		return n != nil
	case *view.ErrorBoundaryNode:
		return n != nil
	case *view.SuspenseNode:
		return n != nil
	case *view.AwaitNode:
		return n != nil
	case *view.FragmentNode:
		if n == nil {
			return false
		}
		for _, item := range n.Items {
			if child, ok := item.(view.Node); ok && containsBindTextOrInt(child) {
				return true
			}
		}
	}
	return false
}

func (r *ssrRenderer) renderElement(ctx context.Context, b *strings.Builder, el *view.ElementNode) {
	if !isValidHTMLTag(el.Tag) {
		return
	}
	// A nested <script>/<style> inside a script or style raw-text element would
	// terminate the outer element at its own end tag, so it is never rendered.
	if r.rawTextTag != "" && rawTextElementTag(el.Tag) != "" {
		return
	}
	var (
		attrs        []renderedAttr
		classes      []string
		staticStyles []view.StyleItem
		dynVars      []struct{ name, val string }
		children     []view.Node
		isDynamic    bool
		bindVal      string
		hasBindVal   bool
		bindSel      string
		hasBindSel   bool
	)

	appendAttr := func(name, val string, isBool, present bool) {
		if !isValidHTMLAttrName(name) {
			return
		}
		// Inline style attributes violate the strict CSP; styling goes through css.
		if strings.EqualFold(name, "style") {
			return
		}
		if strings.EqualFold(name, "class") {
			if val != "" {
				classes = append(classes, val)
			}
			return
		}
		for i := range attrs {
			// HTML attribute names are case-insensitive, so TITLE overrides title.
			if strings.EqualFold(attrs[i].name, name) {
				attrs[i].value = val
				attrs[i].isBool = isBool
				attrs[i].present = present
				return
			}
		}
		attrs = append(attrs, renderedAttr{name: name, value: val, isBool: isBool, present: present})
	}

	elWhenIdx := 0
	for _, item := range el.Items {
		if item == nil {
			continue
		}
		switch it := item.(type) {
		case view.Attr:
			if !isValidHTMLAttrName(it.Name) || sanitize.IsBlockedAttr(it.Name) || equalFoldASCII(it.Name, "style") {
				continue
			}
			val := it.Value
			if !it.BypassURLSanitize {
				if strings.EqualFold(it.Name, "srcset") {
					val = sanitize.Srcset(val)
					if val == "" {
						continue
					}
				} else if sanitize.IsURLAttr(it.Name) {
					val, _ = sanitize.URL(val)
				}
			}
			// Animation values are not URL attributes, so BypassURLSanitize never exempts them.
			if isSVGAnimFastAttr(it.Name) {
				val = sanitizeFastSVGAnimValue(it.Name, val)
			}
			appendAttr(it.Name, val, it.Bool, it.Set)

		case view.DynamicAttr:
			isDynamic = true
			if !isValidHTMLAttrName(it.Name) || sanitize.IsBlockedAttr(it.Name) || equalFoldASCII(it.Name, "style") {
				continue
			}
			var val string
			if it.Eval != nil {
				val = it.Eval(rx.Untracked())
			}
			if strings.EqualFold(it.Name, "srcset") {
				val = sanitize.Srcset(val)
				if val == "" {
					continue
				}
			} else if sanitize.IsURLAttr(it.Name) {
				val, _ = sanitize.URL(val)
			} else if isSVGAnimFastAttr(it.Name) {
				val = sanitizeFastSVGAnimValue(it.Name, val)
			}
			appendAttr(it.Name, val, false, it.KeepEmpty || val != "")

		case view.DynamicBoolAttr:
			isDynamic = true
			if !isValidHTMLAttrName(it.Name) || sanitize.IsBlockedAttr(it.Name) || equalFoldASCII(it.Name, "style") {
				continue
			}
			var on bool
			if it.Eval != nil {
				on = it.Eval(rx.Untracked())
			}
			appendAttr(it.Name, "", true, on)

		case view.BindValueItem:
			isDynamic = true
			if it.Peek != nil {
				bindVal = it.Peek()
				hasBindVal = true
				if !strings.EqualFold(el.Tag, "textarea") {
					appendAttr("value", bindVal, false, true)
				}
			}

		case view.BindCheckedItem:
			isDynamic = true
			if it.Peek != nil && it.Peek() {
				appendAttr("checked", "", true, true)
			}

		case view.BindSelectItem:
			isDynamic = true
			if it.Peek != nil {
				bindSel = it.Peek()
				hasBindSel = true
			}

		case view.BindFilesItem, view.EventHandler, view.RefBinding, view.MountHook, view.UnmountHook:
			isDynamic = true

		case view.StyleItem:
			staticStyles = append(staticStyles, it)

		case view.DynamicStyleItem:
			isDynamic = true
			entries := css.WithWhenSublayer(it.Entries, elWhenIdx)
			elWhenIdx++
			r.recordCSS(entries)
			if it.When != nil && it.When(rx.Untracked()) && it.ClassName != "" {
				classes = append(classes, it.ClassName)
			}

		case view.DynamicCSSVarItem:
			isDynamic = true
			var val string
			if it.Eval != nil {
				val = it.Eval(rx.Untracked())
			}
			dynVars = append(dynVars, struct{ name, val string }{name: it.VarName, val: val})

		case view.ExternalClassItem:
			if it.ClassName != "" {
				classes = append(classes, it.ClassName)
			}

		case view.HeadDirective:
			if r.rejectDocumentNodes {
				r.chunkErr = errcode.New(errcode.AppInvalidConfig, "document-only node is unsupported in fragment rendering", nil)
				continue
			}
			if r.hc != nil {
				r.hc.Add(it)
			}

		case view.Node:
			children = append(children, it)
		}
	}

	if len(staticStyles) > 0 {
		cls, entries := css.MergeSheets(staticStyles...)
		r.recordCSS(entries)
		if cls != "" {
			classes = append([]string{cls}, classes...)
		}
	}

	if !isDynamic && isRCDATAOrRAWTEXT(el.Tag) {
		for _, child := range children {
			if containsBindTextOrInt(child) {
				isDynamic = true
				break
			}
		}
	}

	var elScope string
	if isDynamic {
		elScope = r.nextScope()
		if len(dynVars) > 0 {
			for _, dv := range dynVars {
				if r.sink != nil {
					r.sink.AddVarRule(elScope, dv.name, dv.val)
				}
				if r.chunkCSS != nil {
					rule := css.EscapeCSS(`[data-fw="` + elScope + `"]{` + dv.name + `:` + dv.val + `}`)
					key := "var:" + elScope + "|" + dv.name
					if _, exists := r.chunkCSSSeen[key]; !exists {
						r.chunkCSSSeen[key] = struct{}{}
						*r.chunkCSS = append(*r.chunkCSS, cssChunkRule{
							Hash:  key,
							Layer: "",
							Rule:  rule,
						})
					}
				}
			}
		}
	}

	// Only a BindSelect-bound <select> (or a <select> nested in one) selects an
	// option; a plain nested <select> must not inherit the outer binding.
	prevBoundSel, prevBoundSelVal := r.inBoundSelect, r.boundSelectVal
	if strings.EqualFold(el.Tag, "select") {
		r.inBoundSelect, r.boundSelectVal = hasBindSel, bindSel
	} else if r.inBoundSelect && strings.EqualFold(el.Tag, "option") &&
		boundOptionSelected(attrs, children, r.boundSelectVal) {
		appendAttr("selected", "", true, true)
	}

	b.WriteByte('<')
	b.WriteString(el.Tag)
	if len(classes) > 0 {
		b.WriteString(` class="`)
		for i, cls := range classes {
			if i > 0 {
				b.WriteByte(' ')
			}
			writeFastEscapedAttr(b, cls)
		}
		b.WriteByte('"')
	}
	for _, a := range attrs {
		if !a.present {
			continue
		}
		b.WriteByte(' ')
		b.WriteString(a.name)
		if !a.isBool {
			b.WriteString(`="`)
			writeFastEscapedAttr(b, a.value)
			b.WriteByte('"')
		}
	}
	if isDynamic {
		b.WriteString(` data-fw="`)
		b.WriteString(elScope)
		b.WriteByte('"')
	}
	b.WriteByte('>')

	if isVoidTag(el.Tag) {
		return
	}

	prevRaw := r.inRawText
	prevRawTag := r.rawTextTag
	if isRCDATAOrRAWTEXT(el.Tag) {
		r.inRawText = true
	}
	if rt := rawTextElementTag(el.Tag); rt != "" {
		r.rawTextTag = rt
	}
	if isLFDroppedAfterStartTag(el.Tag) {
		// The HTML parser drops one LF right after these start tags. Content
		// is built first so an extra LF can be written when it starts with one,
		// which keeps the parsed text equal to the client path.
		var inner strings.Builder
		r.renderElementContent(ctx, &inner, el.Tag, children, hasBindVal, bindVal)
		if s := inner.String(); s != "" && s[0] == '\n' {
			b.WriteByte('\n')
		}
		b.WriteString(inner.String())
	} else {
		r.renderElementContent(ctx, b, el.Tag, children, hasBindVal, bindVal)
	}
	r.inRawText = prevRaw
	r.rawTextTag = prevRawTag
	r.inBoundSelect, r.boundSelectVal = prevBoundSel, prevBoundSelVal

	b.WriteString("</")
	b.WriteString(el.Tag)
	b.WriteByte('>')
}

// isLFDroppedAfterStartTag reports whether the HTML parser drops a LF that
// directly follows the start tag of tag.
func isLFDroppedAfterStartTag(tag string) bool {
	return strings.EqualFold(tag, "pre") || strings.EqualFold(tag, "listing") || strings.EqualFold(tag, "textarea")
}

// renderElementContent writes the content of an element: its children, then
// the bound value of a childless textarea.
func (r *ssrRenderer) renderElementContent(ctx context.Context, b *strings.Builder, tag string, children []view.Node, hasBindVal bool, bindVal string) {
	if len(children) == 1 && !r.inRawText && r.renderSoleBind(b, children[0]) {
		return
	}
	for _, child := range children {
		r.renderNode(ctx, b, child)
	}
	if hasBindVal && strings.EqualFold(tag, "textarea") && len(children) == 0 {
		writeFastEscapedAttr(b, bindVal)
	}
}

// renderSoleBind writes a bound text or int that is the only child of its
// element, and reports whether node is one. The element's end tag closes the
// slot, so only the opening marker is written: hydration needs it to find the
// slot by scope, and needs no closing marker to tell where the text stops.
func (r *ssrRenderer) renderSoleBind(b *strings.Builder, node view.Node) bool {
	var val string
	switch n := node.(type) {
	case *view.BindTextNode:
		if n == nil {
			return false
		}
		if n.Eval != nil {
			val = n.Eval(rx.Untracked())
		}
	case *view.BindIntNode:
		if n == nil {
			return false
		}
		var v int
		if n.Eval != nil {
			v = n.Eval(rx.Untracked())
		}
		val = strconv.Itoa(v)
	default:
		return false
	}
	b.WriteString("<!--$")
	b.WriteString(r.nextScope())
	b.WriteString("-->")
	writeFastEscapedAttr(b, val)
	return true
}

// boundOptionSelected reports whether an <option> is the one selected by a
// BindSelect value. The option value is its value attribute, or otherwise its
// static text with whitespace collapsed, as the browser computes it. Options
// with dynamic children are left unmarked because their text is not known here.
func boundOptionSelected(attrs []renderedAttr, children []view.Node, bound string) bool {
	for i := range attrs {
		if strings.EqualFold(attrs[i].name, "value") {
			return attrs[i].present && attrs[i].value == bound
		}
	}
	var text strings.Builder
	for _, c := range children {
		switch t := c.(type) {
		case view.TextNode:
			text.WriteString(t.Content)
		case *view.TextNode:
			if t == nil {
				continue
			}
			text.WriteString(t.Content)
		default:
			return false
		}
	}
	return strings.Join(strings.Fields(text.String()), " ") == bound
}
