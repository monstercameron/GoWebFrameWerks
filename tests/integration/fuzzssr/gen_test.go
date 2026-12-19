//go:build !js || !wasm

package fuzzssr

import (
	"context"
	"errors"

	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/head"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

var hostileStrings = []string{
	"",
	"plain text",
	"</script><script>alert(1)</script>",
	"</ScRiPt></SCRIPT>",
	"</style><img src=x onerror=alert(1)>",
	"</STYLE>",
	"</textarea><script>alert(1)</script>",
	"</title><svg onload=alert(1)>",
	"<!-- <script>alert(1)</script> -->",
	"--><div>breakout</div><!--",
	"--!><script>alert(1)</script>",
	`"><img src=x onerror=1>`,
	`'><svg/onload=1>`,
	"`backtick` \"double\" 'single' <tag> &amp; &lt;",
	"null\x00byte\x00here",
	"\xff\xfe\xfd invalid utf8 \xc0\xaf \xed\xa0\x80",
	"line\u2028sep\u2029para",
	"javascript:alert(1)",
	"JaVa\tScRiPt:alert(1)",
	"java\nscript:alert(1)",
	"java\rscript:alert(1)",
	"java\x00script:alert(1)",
	" \t\njavascript:alert(1)",
	"vbscript:msgbox(1)",
	"data:text/html,<script>alert(1)</script>",
	"data:image/svg+xml,<svg onload=alert(1)>",
	"https://example.com/ok?a=1&b=2#frag",
	"a.png,javascript:alert(1) 2x",
	"a.png 1x, data:text/html,boom 2x, https://cdn.example/b.png 2x",
	"javascript:alert(1);https://example.com/ok",
	"&#106;avascript:alert(1)",
	"&#x09;javascript:alert(1)",
	"unicode: café 日本語 🚀",
}

var hostileTags = []string{
	"div", "span", "p", "a", "img", "input", "textarea", "title", "option",
	"select", "button", "svg", "path", "br", "hr", "script", "style", "iframe",
	"object", "embed", "meta", "base", "form", "custom-el",
	"DIV", "ScRiPt", "StYlE", "TEXTAREA", "div onclick=alert(1)", "div><script>",
	"1invalid", "-bad", "", "div\x00x", "div\n",
}

var hostileAttrNames = []string{
	"id", "class", "CLASS", "title", "TITLE", "href", "HREF", "xlink:href",
	"src", "SRC", "srcset", "SRCSET", "action", "formaction", "poster", "cite",
	"value", "values", "to", "from", "by", "data-test", "aria-label",
	"onclick", "OnClick", "ONERROR", "onmouseover", "on\x00click", " onfocus",
	"srcdoc", "SRCDOC", "style", "STYLE", `id="x" onclick="1"`, "1bad", "a=b",
	"a>b", "", "\x00href",
}

var safeAttrNames = []string{
	"id", "class", "title", "alt", "placeholder", "value", "rel", "target",
	"lang", "dir", "role", "tabindex", "data-x", "aria-label", "href", "src",
	"srcset", "action", "formaction", "poster", "cite", "values", "to", "from", "by",
}

var safeURLAttrs = []string{"href", "src", "action", "formaction", "poster", "cite", "srcset"}

var safeCSSProps = []string{
	"red", "blue", "#112233", "rgb(10,20,30)", "100%", "bold",
}

// fuzzReader consumes fuzz bytes deterministically without running out of data.
type fuzzReader struct {
	data []byte
	pos  int
}

func newFuzzReader(data []byte) *fuzzReader {
	return &fuzzReader{data: data}
}

func (f *fuzzReader) nextByte() byte {
	if len(f.data) == 0 {
		return 0
	}
	b := f.data[f.pos%len(f.data)]
	f.pos++
	return b
}

func (f *fuzzReader) nextBool() bool {
	return f.nextByte()&1 == 1
}

func (f *fuzzReader) nextInt(n int) int {
	if n <= 0 {
		return 0
	}
	return int(f.nextByte()) % n
}

func (f *fuzzReader) nextSignedInt() int {
	b0 := int(f.nextByte())
	b1 := int(f.nextByte())
	return (b0<<8 | b1) - 32768
}

func (f *fuzzReader) nextString() string {
	mode := f.nextInt(4)
	if mode < 2 {
		return hostileStrings[f.nextInt(len(hostileStrings))]
	}
	length := f.nextInt(28)
	if len(f.data) == 0 {
		return ""
	}
	buf := make([]byte, length)
	for i := range buf {
		buf[i] = f.nextByte()
	}
	if mode == 3 {
		// Combine a hostile prefix/suffix with raw fuzz bytes.
		return hostileStrings[f.nextInt(len(hostileStrings))] + string(buf)
	}
	return string(buf)
}

func (f *fuzzReader) nextSafeKey(idx int) string {
	switch f.nextInt(3) {
	case 0:
		return hostileStrings[f.nextInt(len(hostileStrings))]
	case 1:
		return "k-" + string(rune('a'+(idx%26)))
	default:
		return f.nextString()
	}
}

type treeBudget struct {
	remaining int
}

func (b *treeBudget) take() bool {
	if b.remaining <= 0 {
		return false
	}
	b.remaining--
	return true
}

func buildPublicTree(f *fuzzReader, depth int, budget *treeBudget) h.Node {
	if depth <= 0 || !budget.take() {
		return h.T(f.nextString())
	}

	switch f.nextInt(14) {
	case 0:
		return h.None()
	case 1:
		return h.T(f.nextString())
	case 2:
		return h.Int(f.nextSignedInt())
	case 3:
		s := f.nextString()
		return h.BindText(rx.New(s).Get)
	case 4:
		v := f.nextSignedInt()
		return h.BindInt(rx.New(v).Get)
	case 5:
		cond := rx.New(f.nextBool())
		txt := rx.New(f.nextString())
		return h.TextIf(cond.Get, txt.Get)
	case 6:
		raw := f.nextString()
		return h.RawHTML(sanitize.HTML(raw, sanitize.DefaultPolicy()))
	case 7:
		cond := f.nextBool()
		return h.IfElse(
			func(*rx.Track) bool { return cond },
			func(context.Context) h.Node { return buildPublicTree(f, depth-1, budget) },
			func(context.Context) h.Node { return buildPublicTree(f, depth-1, budget) },
		)
	case 8:
		sel := f.nextInt(3)
		return h.Switch(
			func(*rx.Track) int { return sel },
			h.Case(0, func(context.Context) h.Node { return buildPublicTree(f, depth-1, budget) }),
			h.Case(1, func(context.Context) h.Node { return buildPublicTree(f, depth-1, budget) }),
			h.Default[int](func(context.Context) h.Node { return buildPublicTree(f, depth-1, budget) }),
		)
	case 9:
		count := f.nextInt(4)
		seen := make(map[string]struct{}, count)
		rows := make([]string, 0, count)
		for i := range count {
			k := f.nextSafeKey(i)
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			rows = append(rows, k)
		}
		list := rx.NewKeyedList(rows, func(s string) string { return s })
		return h.For(list, func(_ context.Context, item rx.Read[string], idx rx.Read[int]) h.Node {
			return h.Li(
				h.Attr("data-idx", string(rune('0'+(idx.Peek()%10)))),
				h.T(item.Peek()),
				buildPublicTree(f, depth-1, budget),
			)
		})
	case 10:
		shouldPanic := f.nextInt(4) == 0
		return h.ErrorBoundary(
			func(err error, _ func()) h.Node {
				return h.Span(h.T("err:" + err.Error()))
			},
			func(context.Context) h.Node {
				if shouldPanic {
					panic(errors.New(f.nextString()))
				}
				return buildPublicTree(f, depth-1, budget)
			},
		)
	case 11:
		target := "modal-" + string(rune('a'+f.nextInt(3)))
		return h.Fragment(
			h.Portal("#"+target, func(context.Context) h.Node {
				return buildPublicTree(f, depth-1, budget)
			}),
			app.PortalSlot(target),
		)
	case 12:
		items := make([]h.Item, 0, 4)
		n := 1 + f.nextInt(3)
		for range n {
			items = append(items, buildPublicTree(f, depth-1, budget))
		}
		return h.Fragment(items...)
	default:
		return buildPublicElement(f, depth, budget)
	}
}

func buildPublicElement(f *fuzzReader, depth int, budget *treeBudget) h.Node {
	var items []h.Item
	nAttrs := f.nextInt(5)
	for range nAttrs {
		items = append(items, buildPublicAttr(f))
	}
	if f.nextInt(3) == 0 {
		items = append(items, css.Style(css.Color(safeCSSProps[f.nextInt(len(safeCSSProps))])))
	}
	if f.nextInt(4) == 0 {
		on := f.nextBool()
		items = append(items, css.When(func(*rx.Track) bool { return on }, css.Background(safeCSSProps[f.nextInt(len(safeCSSProps))])))
	}
	if f.nextInt(5) == 0 {
		items = append(items, head.Title(f.nextString()))
		items = append(items, head.Meta(f.nextString(), f.nextString()))
		items = append(items, head.Canonical(f.nextString()))
		items = append(items, head.JSONLD(`{"k":"`+f.nextString()+`"}`))
	}

	tagChoice := f.nextInt(14)
	switch tagChoice {
	case 0:
		return h.Br(items...)
	case 1:
		return h.Hr(items...)
	case 2:
		items = append(items, h.Src(f.nextString()), h.Srcset(f.nextString()), h.Alt(f.nextString()))
		return h.Img(items...)
	case 3:
		sig := rx.New(f.nextString())
		chk := rx.New(f.nextBool())
		items = append(items, h.BindValue(sig), h.BindChecked(chk))
		return h.Input(items...)
	case 4:
		items = append(items, h.Href(f.nextString()), h.TitleAttr(f.nextString()))
		items = appendChildren(items, f, depth, budget)
		return h.A(items...)
	case 5:
		sig := rx.New(f.nextString())
		items = append(items, h.BindValue(sig))
		if f.nextBool() {
			items = append(items, h.T(f.nextString()))
		}
		return h.Textarea(items...)
	case 6:
		items = append(items, h.T(f.nextString()))
		return h.Title(items...)
	case 7:
		items = append(items, h.Value(f.nextString()), h.T(f.nextString()))
		return h.Option(items...)
	case 8:
		items = appendChildren(items, f, depth, budget)
		return h.Select(items...)
	case 9:
		items = appendChildren(items, f, depth, budget)
		return h.Span(items...)
	case 10:
		items = appendChildren(items, f, depth, budget)
		return h.P(items...)
	case 11:
		items = appendChildren(items, f, depth, budget)
		return h.Button(items...)
	case 12:
		items = append(items, h.Attr("viewBox", "0 0 10 10"), h.Path(h.D("M0 0L10 10")))
		return h.Svg(items...)
	default:
		items = appendChildren(items, f, depth, budget)
		return h.Div(items...)
	}
}

func appendChildren(items []h.Item, f *fuzzReader, depth int, budget *treeBudget) []h.Item {
	nChildren := f.nextInt(4)
	for range nChildren {
		items = append(items, buildPublicTree(f, depth-1, budget))
	}
	return items
}

func buildPublicAttr(f *fuzzReader) h.Item {
	switch f.nextInt(8) {
	case 0:
		name := safeAttrNames[f.nextInt(len(safeAttrNames))]
		return h.Attr(name, f.nextString())
	case 1:
		name := safeAttrNames[f.nextInt(len(safeAttrNames))]
		val := f.nextString()
		return h.BindAttr(name, func(*rx.Track) string { return val })
	case 2:
		return h.Disabled(f.nextBool())
	case 3:
		on := f.nextBool()
		return h.BindBoolAttr("data-flag", func(*rx.Track) bool { return on })
	case 4:
		u := safeURLAttrs[f.nextInt(len(safeURLAttrs))]
		return h.Attr(u, f.nextString())
	case 5:
		return h.ID(f.nextString())
	case 6:
		return h.Data("fuzz", f.nextString())
	default:
		return h.Aria("label", f.nextString())
	}
}

func buildRawViewTree(f *fuzzReader, depth int, budget *treeBudget) h.Node {
	if depth <= 0 || !budget.take() {
		return view.TextNode{Content: f.nextString()}
	}

	switch f.nextInt(12) {
	case 0:
		return view.NoneNode{}
	case 1:
		return view.TextNode{Content: f.nextString()}
	case 2:
		return &view.TextNode{Content: f.nextString()}
	case 3:
		s := f.nextString()
		return &view.BindTextNode{Eval: func(view.TrackToken) string { return s }}
	case 4:
		v := f.nextSignedInt()
		return &view.BindIntNode{Eval: func(view.TrackToken) int { return v }}
	case 5:
		cond := f.nextBool()
		return &view.CondNode{
			When:      func(view.TrackToken) bool { return cond },
			Then:      func(context.Context) view.Node { return buildRawViewTree(f, depth-1, budget) },
			Otherwise: func(context.Context) view.Node { return buildRawViewTree(f, depth-1, budget) },
		}
	case 6:
		idx := f.nextInt(2)
		return &view.SwitchNode{
			Eval: func(view.TrackToken) (int, func(context.Context) view.Node) {
				if idx == 0 {
					return 0, func(context.Context) view.Node { return buildRawViewTree(f, depth-1, budget) }
				}
				return 1, nil
			},
		}
	case 7:
		count := f.nextInt(3)
		rows := make([]view.ForRow, count)
		for i := range count {
			key := f.nextString()
			child := buildRawViewTree(f, depth-1, budget)
			rows[i] = view.ForRow{
				Key:    key,
				Render: func(context.Context) view.Node { return child },
			}
		}
		return &view.ForNode{
			Rows: func(view.TrackToken) []view.ForRow { return rows },
		}
	case 8:
		shouldPanic := f.nextInt(4) == 0
		msg := f.nextString()
		return &view.ErrorBoundaryNode{
			Child: func(context.Context) view.Node {
				if shouldPanic {
					panic(msg)
				}
				return buildRawViewTree(f, depth-1, budget)
			},
			Fallback: func(err error, _ func()) view.Node {
				return view.TextNode{Content: err.Error()}
			},
		}
	case 9:
		return &view.PortalSlotNode{ID: f.nextString()}
	case 10:
		items := make([]view.Item, 0, 3)
		for range 1 + f.nextInt(3) {
			items = append(items, buildRawViewTree(f, depth-1, budget))
		}
		return &view.FragmentNode{Items: items}
	default:
		tag := hostileTags[f.nextInt(len(hostileTags))]
		items := make([]view.Item, 0, 8)
		nAttrs := f.nextInt(5)
		for range nAttrs {
			name := hostileAttrNames[f.nextInt(len(hostileAttrNames))]
			val := f.nextString()
			switch f.nextInt(3) {
			case 0:
				items = append(items, view.Attr{
					Name:  name,
					Value: val,
					Bool:  f.nextInt(5) == 0,
					Set:   f.nextInt(5) != 0,
				})
			case 1:
				v := val
				items = append(items, view.DynamicAttr{
					Name: name,
					Eval: func(view.TrackToken) string { return v },
				})
			default:
				on := f.nextBool()
				items = append(items, view.DynamicBoolAttr{
					Name: name,
					Eval: func(view.TrackToken) bool { return on },
				})
			}
		}
		nChildren := f.nextInt(4)
		lowTag := tag
		isRawOrRCDATA := lowTag == "script" || lowTag == "SCRIPT" || lowTag == "ScRiPt" ||
			lowTag == "style" || lowTag == "STYLE" || lowTag == "StYlE" ||
			lowTag == "textarea" || lowTag == "TEXTAREA" || lowTag == "title" || lowTag == "option"
		for range nChildren {
			if isRawOrRCDATA {
				// Avoid known BUG #4 (nested elements inside RAWTEXT/RCDATA) so the
				// fuzzer keeps exploring text/bind/control-flow edge cases.
				items = append(items, view.TextNode{Content: f.nextString()})
				continue
			}
			items = append(items, buildRawViewTree(f, depth-1, budget))
		}
		return &view.ElementNode{Tag: tag, Items: items}
	}
}

func buildTextRoundTripTree(f *fuzzReader, depth int, budget *treeBudget, want *[]string) h.Node {
	if depth <= 0 || !budget.take() {
		s := f.nextString()
		*want = append(*want, s)
		return h.T(s)
	}

	switch f.nextInt(8) {
	case 0:
		s := f.nextString()
		*want = append(*want, s)
		return h.T(s)
	case 1:
		s := f.nextString()
		*want = append(*want, s)
		return h.BindText(rx.New(s).Get)
	case 2:
		s := f.nextString()
		*want = append(*want, s)
		return h.Textarea(h.T(s))
	case 3:
		s := f.nextString()
		*want = append(*want, s)
		return h.Title(h.T(s))
	case 4:
		cond := f.nextBool()
		var child h.Node
		if cond {
			child = buildTextRoundTripTree(f, depth-1, budget, want)
		}
		return h.IfElse(
			func(*rx.Track) bool { return cond },
			func(context.Context) h.Node { return child },
			func(context.Context) h.Node { return h.None() },
		)
	case 5:
		// Pre-build children so traversal order matches rendered order.
		n := 1 + f.nextInt(3)
		children := make([]h.Node, n)
		for i := range n {
			children[i] = buildTextRoundTripTree(f, depth-1, budget, want)
		}
		return h.Ul(func() []h.Item {
			items := make([]h.Item, len(children))
			for i, c := range children {
				items[i] = h.Li(c)
			}
			return items
		}()...)
	case 6:
		n := f.nextInt(3)
		items := make([]h.Item, n)
		for i := range n {
			items[i] = buildTextRoundTripTree(f, depth-1, budget, want)
		}
		return h.Fragment(items...)
	default:
		n := 1 + f.nextInt(3)
		items := make([]h.Item, 0, n+1)
		items = append(items, h.TitleAttr(f.nextString()))
		for range n {
			items = append(items, buildTextRoundTripTree(f, depth-1, budget, want))
		}
		if f.nextBool() {
			return h.Span(items...)
		}
		return h.Div(items...)
	}
}
