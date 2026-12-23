package h

import (
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

func compactItems(items []Item) []Item {
	if len(items) == 0 {
		return nil
	}
	needsFlatten := false
	for _, it := range items {
		if it == nil {
			needsFlatten = true
			break
		}
		if _, ok := it.(view.ItemGroup); ok {
			needsFlatten = true
			break
		}
	}
	if !needsFlatten {
		return items
	}
	out := make([]Item, 0, len(items))
	var appendFlat func(list []Item)
	appendFlat = func(list []Item) {
		for _, it := range list {
			if it == nil {
				continue
			}
			if g, ok := it.(view.ItemGroup); ok {
				appendFlat(g.Items)
				continue
			}
			out = append(out, it)
		}
	}
	appendFlat(items)
	return out
}

// Items groups multiple Items (such as attributes, styles, refs, and event
// handlers) into a single composable Item that element builders flatten
// automatically.
//
// Deprecated: Items is an alias of Group and behaves identically. Group is the
// canonical name: the reference docs, llms.txt and the component guides all
// use it, and the two names had drifted apart in the docs. Call Group in new
// code. Items stays so existing code keeps compiling.
func Items(items ...Item) Item {
	return Group(items...)
}

func elem(tag string, items ...Item) Node {
	warnDuplicateIDs(tag, items)
	return &view.ElementNode{
		Tag:     tag,
		Items:   compactItems(items),
		SafeTag: true,
	}
}

func isValidTagName(tag string) bool {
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

func isBlockedElemTag(tag string) bool {
	switch normalizeAttrName(tag) {
	case "script", "style", "iframe", "object", "embed", "base", "meta", "applet", "frame", "frameset":
		return true
	default:
		return false
	}
}

// Elem constructs an HTML or SVG element node with the given tag name and items.
// Tag names must match ^[a-zA-Z][a-zA-Z0-9-]*$ and must not name raw dangerous
// HTML tags (script, style, iframe, object, embed, base, meta, applet, frame,
// frameset); invalid or blocked tags panic in dev builds and drop to None() in
// production builds. Framework document shells use the dedicated typed builders.
func Elem(tag string, items ...Item) Node {
	if !isValidTagName(tag) || isBlockedElemTag(tag) {
		if !isProduction {
			panic(errcode.New(errcode.SecUnsafeAttr, "blocked unsafe HTML tag in h.Elem: "+tag, nil))
		}
		return None()
	}
	return elem(tag, items...)
}

// Fragment groups multiple Items or Nodes without adding a wrapper DOM element.
//
// Shortcut, OnDocument, OnWindow and head directives work in it, because they
// need no element. Anything that does, such as an attribute, a class, an
// element listener, a ref or OnMount, has no effect here; a development build
// (-tags fwdev) and testkit report it.
func Fragment(items ...Item) Node {
	return &view.FragmentNode{
		Items: compactItems(items),
	}
}

// None returns a node that renders nothing.
func None() Node {
	return view.NoneNode{}
}

// WhenItem conditionally includes items when cond is true, or returns nil when false.
func WhenItem(cond bool, items ...Item) Item {
	if !cond || len(items) == 0 {
		return nil
	}
	return Group(items...)
}

// RawHTML renders pre-sanitized HTML produced exclusively by sanitize.HTML or
// sanitize.TrustedHTML.
func RawHTML(safe sanitize.SafeHTML) Node {
	return view.RawHTMLNode{HTML: safe.String()}
}

// Div creates a <div> element.
func Div(items ...Item) Node { return elem("div", items...) }

// Span creates a <span> element.
func Span(items ...Item) Node { return elem("span", items...) }

// Main creates a <main> element.
func Main(items ...Item) Node { return elem("main", items...) }

// Section creates a <section> element.
func Section(items ...Item) Node { return elem("section", items...) }

// Article creates an <article> element.
func Article(items ...Item) Node { return elem("article", items...) }

// Header creates a <header> element.
func Header(items ...Item) Node { return elem("header", items...) }

// Footer creates a <footer> element.
func Footer(items ...Item) Node { return elem("footer", items...) }

// Nav creates a <nav> element.
func Nav(items ...Item) Node { return elem("nav", items...) }

// Aside creates an <aside> element.
func Aside(items ...Item) Node { return elem("aside", items...) }

// H1 creates an <h1> element.
func H1(items ...Item) Node { return elem("h1", items...) }

// H2 creates an <h2> element.
func H2(items ...Item) Node { return elem("h2", items...) }

// H3 creates an <h3> element.
func H3(items ...Item) Node { return elem("h3", items...) }

// H4 creates an <h4> element.
func H4(items ...Item) Node { return elem("h4", items...) }

// H5 creates an <h5> element.
func H5(items ...Item) Node { return elem("h5", items...) }

// H6 creates an <h6> element.
func H6(items ...Item) Node { return elem("h6", items...) }

// P creates a <p> element.
func P(items ...Item) Node { return elem("p", items...) }

// Strong creates a <strong> element.
func Strong(items ...Item) Node { return elem("strong", items...) }

// Em creates an <em> element.
func Em(items ...Item) Node { return elem("em", items...) }

// Small creates a <small> element.
func Small(items ...Item) Node { return elem("small", items...) }

// Code creates a <code> element.
func Code(items ...Item) Node { return elem("code", items...) }

// Pre creates a <pre> element.
func Pre(items ...Item) Node { return elem("pre", items...) }

// Blockquote creates a <blockquote> element.
func Blockquote(items ...Item) Node { return elem("blockquote", items...) }

// A creates an <a> element.
func A(items ...Item) Node { return elem("a", items...) }

// Img creates an <img> element.
func Img(items ...Item) Node { return elem("img", items...) }

// Button creates a <button> element. It sets no type attribute, so inside a
// form it submits the form, as in HTML. Use SubmitButton to make submission
// explicit, or h.Type("button") for a button that must not submit.
func Button(items ...Item) Node { return elem("button", items...) }

// SubmitButton creates a <button type="submit"> element that submits the
// enclosing form, unless items set a type explicitly.
func SubmitButton(items ...Item) Node { return elem("button", submitItems(items)...) }

// submitItems appends type="submit" unless a direct h.Type item in items already
// sets the type, so the explicit choice is never emitted twice.
func submitItems(items []Item) []Item {
	for _, it := range items {
		if a, ok := it.(view.Attr); ok && a.Name == "type" {
			return items
		}
	}
	out := make([]Item, 0, len(items)+1)
	out = append(out, items...)
	return append(out, Type("submit"))
}

// Form creates a <form> element.
func Form(items ...Item) Node { return elem("form", items...) }

// Input creates an <input> element.
func Input(items ...Item) Node { return elem("input", items...) }

// Textarea creates a <textarea> element.
func Textarea(items ...Item) Node { return elem("textarea", items...) }

// Select creates a <select> element.
func Select(items ...Item) Node { return elem("select", items...) }

// Option creates an <option> element.
func Option(items ...Item) Node { return elem("option", items...) }

// OptGroup creates an <optgroup> element.
func OptGroup(items ...Item) Node { return elem("optgroup", items...) }

// Label creates a <label> element.
func Label(items ...Item) Node { return elem("label", items...) }

// Fieldset creates a <fieldset> element.
func Fieldset(items ...Item) Node { return elem("fieldset", items...) }

// Legend creates a <legend> element.
func Legend(items ...Item) Node { return elem("legend", items...) }

// Ul creates a <ul> element.
func Ul(items ...Item) Node { return elem("ul", items...) }

// Ol creates an <ol> element.
func Ol(items ...Item) Node { return elem("ol", items...) }

// Li creates an <li> element.
func Li(items ...Item) Node { return elem("li", items...) }

// Table creates a <table> element.
func Table(items ...Item) Node { return elem("table", items...) }

// Thead creates a <thead> element.
func Thead(items ...Item) Node { return elem("thead", items...) }

// Tbody creates a <tbody> element.
func Tbody(items ...Item) Node { return elem("tbody", items...) }

// Tfoot creates a <tfoot> element.
func Tfoot(items ...Item) Node { return elem("tfoot", items...) }

// Tr creates a <tr> element.
func Tr(items ...Item) Node { return elem("tr", items...) }

// Th creates a <th> element.
func Th(items ...Item) Node { return elem("th", items...) }

// Td creates a <td> element.
func Td(items ...Item) Node { return elem("td", items...) }

// Dialog creates a <dialog> element.
func Dialog(items ...Item) Node { return elem("dialog", items...) }

// Details creates a <details> element.
func Details(items ...Item) Node { return elem("details", items...) }

// Summary creates a <summary> element.
func Summary(items ...Item) Node { return elem("summary", items...) }

// Canvas creates a <canvas> element.
func Canvas(items ...Item) Node { return elem("canvas", items...) }

// Br creates a <br> element.
func Br(items ...Item) Node { return elem("br", items...) }

// Hr creates an <hr> element.
func Hr(items ...Item) Node { return elem("hr", items...) }

// Time creates a <time> element.
func Time(items ...Item) Node { return elem("time", items...) }

// Mark creates a <mark> element.
func Mark(items ...Item) Node { return elem("mark", items...) }

// Caption creates a <caption> element. It is the table's caption and must be
// the first child of a Table; use Figcaption for a figure's caption.
func Caption(items ...Item) Node { return elem("caption", items...) }

// Colgroup creates a <colgroup> element.
func Colgroup(items ...Item) Node { return elem("colgroup", items...) }

// Col creates a <col> void element. Children are ignored.
func Col(items ...Item) Node { return elem("col", items...) }

// Figure creates a <figure> element.
func Figure(items ...Item) Node { return elem("figure", items...) }

// Figcaption creates a <figcaption> element. It labels its enclosing Figure.
func Figcaption(items ...Item) Node { return elem("figcaption", items...) }

// Output creates an <output> element.
func Output(items ...Item) Node { return elem("output", items...) }

// Progress creates a <progress> element.
func Progress(items ...Item) Node { return elem("progress", items...) }

// Meter creates a <meter> element.
func Meter(items ...Item) Node { return elem("meter", items...) }

// Dl creates a <dl> description list element.
func Dl(items ...Item) Node { return elem("dl", items...) }

// Dt creates a <dt> description term element.
func Dt(items ...Item) Node { return elem("dt", items...) }

// Dd creates a <dd> description details element.
func Dd(items ...Item) Node { return elem("dd", items...) }

// Abbr creates an <abbr> element.
func Abbr(items ...Item) Node { return elem("abbr", items...) }

// Kbd creates a <kbd> keyboard input element. Nest Kbd for key chords.
func Kbd(items ...Item) Node { return elem("kbd", items...) }

// Sup creates a <sup> superscript element.
func Sup(items ...Item) Node { return elem("sup", items...) }

// Sub creates a <sub> subscript element.
func Sub(items ...Item) Node { return elem("sub", items...) }

// S creates an <s> element for text that is no longer accurate.
func S(items ...Item) Node { return elem("s", items...) }

// U creates a <u> element for unarticulated annotation text.
func U(items ...Item) Node { return elem("u", items...) }

// Q creates a <q> inline quotation element.
func Q(items ...Item) Node { return elem("q", items...) }

// Dfn creates a <dfn> element marking the defining instance of a term.
func Dfn(items ...Item) Node { return elem("dfn", items...) }

// Var creates a <var> variable element.
func Var(items ...Item) Node { return elem("var", items...) }

// Samp creates a <samp> sample output element.
func Samp(items ...Item) Node { return elem("samp", items...) }

// Address creates an <address> contact information element.
func Address(items ...Item) Node { return elem("address", items...) }

// Datalist creates a <datalist> element of predefined input options.
func Datalist(items ...Item) Node { return elem("datalist", items...) }

// Video creates a <video> element.
func Video(items ...Item) Node { return elem("video", items...) }

// Audio creates an <audio> element.
func Audio(items ...Item) Node { return elem("audio", items...) }

// Picture creates a <picture> element. Pair it with Source children.
func Picture(items ...Item) Node { return elem("picture", items...) }

// Source creates a <source> void element for Video, Audio or Picture.
func Source(items ...Item) Node { return elem("source", items...) }

// Track creates a <track> void element for Video or Audio text tracks.
func Track(items ...Item) Node { return elem("track", items...) }

// Wbr creates a <wbr> void element marking an optional line break.
func Wbr(items ...Item) Node { return elem("wbr", items...) }

// Search creates a <search> element grouping search controls.
func Search(items ...Item) Node { return elem("search", items...) }

// Menu creates a <menu> element.
func Menu(items ...Item) Node { return elem("menu", items...) }

// Hgroup creates an <hgroup> heading group element.
func Hgroup(items ...Item) Node { return elem("hgroup", items...) }

// Html creates an <html> element.
func Html(items ...Item) Node { return elem("html", items...) }

// Head creates a <head> element.
func Head(items ...Item) Node { return elem("head", items...) }

// Body creates a <body> element.
func Body(items ...Item) Node { return elem("body", items...) }

// Meta creates a <meta> element.
func Meta(items ...Item) Node { return elem("meta", items...) }

// LinkEl creates a <link> element (named LinkEl to avoid colliding with router.Link).
func LinkEl(items ...Item) Node { return elem("link", items...) }

// Title creates a <title> element.
func Title(items ...Item) Node { return elem("title", items...) }

// Script creates a <script> element.
func Script(items ...Item) Node { return elem("script", items...) }

// Style creates a <style> element.
func Style(items ...Item) Node { return elem("style", items...) }

// Template creates a <template> element.
func Template(items ...Item) Node { return elem("template", items...) }

// Svg creates an <svg> element.
func Svg(items ...Item) Node { return elem("svg", items...) }

// G creates an SVG <g> group element.
func G(items ...Item) Node { return elem("g", items...) }

// Path creates an SVG <path> element.
func Path(items ...Item) Node { return elem("path", items...) }

// Circle creates an SVG <circle> element.
func Circle(items ...Item) Node { return elem("circle", items...) }

// SVGRect creates an SVG <rect> element (named SVGRect so Rect remains the
// bounding rectangle struct returned by ElRef.BoundingRect).
func SVGRect(items ...Item) Node { return elem("rect", items...) }

// Line creates an SVG <line> element.
func Line(items ...Item) Node { return elem("line", items...) }

// Polygon creates an SVG <polygon> element.
func Polygon(items ...Item) Node { return elem("polygon", items...) }

// Defs creates an SVG <defs> element.
func Defs(items ...Item) Node { return elem("defs", items...) }

// LinearGradient creates an SVG <linearGradient> element with exact camelCase tag name.
func LinearGradient(items ...Item) Node { return elem("linearGradient", items...) }

// SVGStop creates an SVG <stop> element (named SVGStop to avoid colliding with h.Stop event option).
func SVGStop(items ...Item) Node { return elem("stop", items...) }

// ClipPath creates an SVG <clipPath> element with exact camelCase tag name.
func ClipPath(items ...Item) Node { return elem("clipPath", items...) }

// ForeignObject creates an SVG <foreignObject> element with exact camelCase tag name.
func ForeignObject(items ...Item) Node { return elem("foreignObject", items...) }
