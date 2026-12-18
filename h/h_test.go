package h_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

type mockHandle struct {
	focused    bool
	blurred    bool
	scrolled   h.ScrollOpts
	modalShown bool
	closed     bool
	selected   bool
	connected  bool
	rect       h.Rect
	rawJS      any
	rawJSOK    bool
}

func (m *mockHandle) Focus()                        { m.focused = true }
func (m *mockHandle) Blur()                         { m.blurred = true }
func (m *mockHandle) ScrollIntoView(o h.ScrollOpts) { m.scrolled = o }
func (m *mockHandle) ShowModal()                    { m.modalShown = true }
func (m *mockHandle) Close()                        { m.closed = true }
func (m *mockHandle) Select()                       { m.selected = true }
func (m *mockHandle) BoundingRect() h.Rect          { return m.rect }
func (m *mockHandle) IsConnected() bool             { return m.connected }
func (m *mockHandle) RawJS() (any, bool)            { return m.rawJS, m.rawJSOK }

type customStringer struct{ id string }

func (c customStringer) String() string { return "custom:" + c.id }

func assertPanicsCode(t *testing.T, wantCode errcode.Code, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected panic with code %s, got nil", wantCode)
		}
		err, ok := r.(error)
		if !ok {
			t.Fatalf("expected error panic, got %T", r)
		}
		got, ok := errcode.CodeOf(err)
		if !ok || got != wantCode {
			t.Fatalf("got panic code %q (ok=%v), want %q", got, ok, wantCode)
		}
	}()
	fn()
}

func TestElementsAndSpecialNodes(t *testing.T) {
	cases := []struct {
		name string
		node h.Node
		want string
	}{
		{"div", h.Div(), "div"},
		{"span", h.Span(), "span"},
		{"main", h.Main(), "main"},
		{"section", h.Section(), "section"},
		{"article", h.Article(), "article"},
		{"header", h.Header(), "header"},
		{"footer", h.Footer(), "footer"},
		{"nav", h.Nav(), "nav"},
		{"aside", h.Aside(), "aside"},
		{"h1", h.H1(), "h1"},
		{"h2", h.H2(), "h2"},
		{"h3", h.H3(), "h3"},
		{"h4", h.H4(), "h4"},
		{"h5", h.H5(), "h5"},
		{"h6", h.H6(), "h6"},
		{"p", h.P(), "p"},
		{"strong", h.Strong(), "strong"},
		{"em", h.Em(), "em"},
		{"small", h.Small(), "small"},
		{"code", h.Code(), "code"},
		{"pre", h.Pre(), "pre"},
		{"blockquote", h.Blockquote(), "blockquote"},
		{"a", h.A(), "a"},
		{"img", h.Img(), "img"},
		{"button", h.Button(), "button"},
		{"form", h.Form(), "form"},
		{"input", h.Input(), "input"},
		{"textarea", h.Textarea(), "textarea"},
		{"select", h.Select(), "select"},
		{"option", h.Option(), "option"},
		{"optgroup", h.OptGroup(), "optgroup"},
		{"label", h.Label(), "label"},
		{"fieldset", h.Fieldset(), "fieldset"},
		{"legend", h.Legend(), "legend"},
		{"ul", h.Ul(), "ul"},
		{"ol", h.Ol(), "ol"},
		{"li", h.Li(), "li"},
		{"table", h.Table(), "table"},
		{"thead", h.Thead(), "thead"},
		{"tbody", h.Tbody(), "tbody"},
		{"tfoot", h.Tfoot(), "tfoot"},
		{"tr", h.Tr(), "tr"},
		{"th", h.Th(), "th"},
		{"td", h.Td(), "td"},
		{"dialog", h.Dialog(), "dialog"},
		{"details", h.Details(), "details"},
		{"summary", h.Summary(), "summary"},
		{"canvas", h.Canvas(), "canvas"},
		{"br", h.Br(), "br"},
		{"hr", h.Hr(), "hr"},
		{"time", h.Time(), "time"},
		{"mark", h.Mark(), "mark"},
		{"html", h.Html(), "html"},
		{"head", h.Head(), "head"},
		{"body", h.Body(), "body"},
		{"meta", h.Meta(), "meta"},
		{"link", h.LinkEl(), "link"},
		{"title", h.Title(), "title"},
		{"script", h.Script(), "script"},
		{"style", h.Style(), "style"},
		{"template", h.Template(), "template"},
		{"svg", h.Svg(), "svg"},
		{"g", h.G(), "g"},
		{"path", h.Path(), "path"},
		{"circle", h.Circle(), "circle"},
		{"rect", h.SVGRect(), "rect"},
		{"line", h.Line(), "line"},
		{"polygon", h.Polygon(), "polygon"},
		{"defs", h.Defs(), "defs"},
		{"linearGradient", h.LinearGradient(), "linearGradient"},
		{"stop", h.SVGStop(), "stop"},
		{"clipPath", h.ClipPath(), "clipPath"},
		{"foreignObject", h.ForeignObject(), "foreignObject"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			el, ok := tc.node.(*view.ElementNode)
			if !ok {
				t.Fatalf("got %T, want *view.ElementNode", tc.node)
			}
			if el.Tag != tc.want {
				t.Fatalf("got tag %q, want %q", el.Tag, tc.want)
			}
			if !el.SafeTag {
				t.Fatalf("built-in element %q should have SafeTag=true", el.Tag)
			}
		})
	}

	// Nil compaction + WhenItem + Fragment + None + RawHTML
	div := h.Div(
		h.WhenItem(false, h.ID("nope")),
		h.WhenItem(true, h.ID("ok")),
		h.WhenItem(true, h.T("a"), h.T("b")),
		h.None(),
		h.RawHTML(sanitize.TrustedHTML("<b>hi</b>")),
	).(*view.ElementNode)
	if len(div.Items) != 5 {
		t.Fatalf("got %d items, want 5", len(div.Items))
	}
	if t1, ok := div.Items[1].(view.TextNode); !ok || t1.Content != "a" {
		t.Fatalf("got %#v, want TextNode(a)", div.Items[1])
	}
	if t2, ok := div.Items[2].(view.TextNode); !ok || t2.Content != "b" {
		t.Fatalf("got %#v, want TextNode(b)", div.Items[2])
	}
	if raw, ok := div.Items[4].(view.RawHTMLNode); !ok || raw.HTML != "<b>hi</b>" {
		t.Fatalf("got %#v, want RawHTMLNode(<b>hi</b>)", div.Items[4])
	}
}

func TestTextBuilders(t *testing.T) {
	if got := h.T("hello").(view.TextNode).Content; got != "hello" {
		t.Fatalf("got %q, want %q", got, "hello")
	}
	if got := h.Int(-42).(view.TextNode).Content; got != "-42" {
		t.Fatalf("got %q, want %q", got, "-42")
	}
	if got := h.Float(3.14159, 2).(view.TextNode).Content; got != "3.14" {
		t.Fatalf("got %q, want %q", got, "3.14")
	}

	if _, ok := h.BindText(nil).(view.TextNode); !ok {
		t.Fatalf("BindText(nil) should return TextNode")
	}
	if _, ok := h.BindInt(nil).(view.TextNode); !ok {
		t.Fatalf("BindInt(nil) should return TextNode")
	}
	if _, ok := h.TextIf(nil, nil).(view.TextNode); !ok {
		t.Fatalf("TextIf(nil, nil) should return TextNode")
	}

	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	name := rx.New("world")
	count := rx.New(7)
	show := rx.New(false)

	bt := h.BindText(name.Get).(*view.BindTextNode)
	bi := h.BindInt(count.Get).(*view.BindIntNode)
	ti := h.TextIf(show.Get, name.Get).(*view.BindTextNode)

	var gotText string
	var gotInt int
	var gotIf string
	rx.WatchSync(ctx, func(tr *rx.Track) {
		gotText = bt.Eval(tr)
		gotInt = bi.Eval(tr)
		gotIf = ti.Eval(tr)
	})
	if gotText != "world" || gotInt != 7 || gotIf != "" {
		t.Fatalf("got (%q, %d, %q), want (%q, %d, %q)", gotText, gotInt, gotIf, "world", 7, "")
	}

	show.Set(true)
	name.Set("go")
	count.Set(99)
	if gotText != "go" || gotInt != 99 || gotIf != "go" {
		t.Fatalf("got (%q, %d, %q), want (%q, %d, %q)", gotText, gotInt, gotIf, "go", 99, "go")
	}
}

func TestAttributesAndSecurity(t *testing.T) {
	urlCases := []struct {
		name string
		item h.Item
		want string
	}{
		{"https", h.Href("https://example.com"), "https://example.com"},
		{"relative", h.Src("/img/a.png"), "/img/a.png"},
		{"mailto", h.Action("mailto:a@b.com"), "mailto:a@b.com"},
		{"tel", h.FormAction("tel:+12345"), "tel:+12345"},
		{"js_blocked", h.Href("javascript:alert(1)"), "about:blank"},
		{"ctrl_char_blocked", h.Poster("java\tscript:alert(1)"), "about:blank"},
		{"data_blocked", h.Cite("data:text/html,<script>"), "about:blank"},
		{"attr_url", h.Attr("xlink:href", "vbscript:msgbox(1)"), "about:blank"},
		{"attr_xlink_tab", h.Attr("xlink:href", "java\tscript:alert(1)"), "about:blank"},
		{"srcset_helper", h.Srcset("ok.png 1x, javascript:alert(1) 2x"), "ok.png 1x"},
		{"attr_srcset", h.Attr("srcset", "ok.png 1x, data:text/html,hi 2x"), "ok.png 1x"},
		{"svg_anim_values", h.Attr("values", "https://ok.com; javascript:alert(1)"), "https://ok.com; about:blank"},
		{"svg_anim_values_safe", h.Attr("values", "0; 10; 20"), "0; 10; 20"},
		{"svg_anim_to", h.Attr("to", "java\tscript:alert(1)"), "about:blank"},
		{"svg_anim_from", h.Attr("from", "vbscript:msgbox(1)"), "about:blank"},
		{"svg_anim_by", h.Attr("by", "data:text/html,<script>alert(1)</script>"), "about:blank"},
		{"svg_anim_to_safe", h.Attr("to", "100px"), "100px"},
		{"unsafe_url", h.UnsafeURL("href", "javascript:void(0)"), "javascript:void(0)"},
	}
	for _, tc := range urlCases {
		t.Run(tc.name, func(t *testing.T) {
			a, ok := tc.item.(view.Attr)
			if !ok {
				t.Fatalf("got %T, want view.Attr", tc.item)
			}
			if a.Value != tc.want {
				t.Fatalf("got %q, want %q", a.Value, tc.want)
			}
		})
	}

	// Blocked/invalid attr panic assertions live in h_dev_test.go (prod drops to nil in h_prod_test.go).

	// Standard attributes
	attrs := []struct {
		item h.Item
		name string
		val  string
	}{
		{h.ID("i"), "id", "i"},
		{h.Type("text"), "type", "text"},
		{h.Alt("a"), "alt", "a"},
		{h.Name("n"), "name", "n"},
		{h.HtmlFor("f"), "for", "f"},
		{h.Value("v"), "value", "v"},
		{h.Placeholder("p"), "placeholder", "p"},
		{h.Role("button"), "role", "button"},
		{h.TabIndex(-1), "tabindex", "-1"},
		{h.TestID("tid"), "data-testid", "tid"},
		{h.Aria("label", "Close"), "aria-label", "Close"},
		{h.Data("id", "42"), "data-id", "42"},
		{h.Rel("noopener"), "rel", "noopener"},
		{h.Target("_blank"), "target", "_blank"},
		{h.Lang("en"), "lang", "en"},
		{h.Dir("ltr"), "dir", "ltr"},
		{h.Charset("utf-8"), "charset", "utf-8"},
		{h.Content("c"), "content", "c"},
		{h.CrossOrigin("anonymous"), "crossorigin", "anonymous"},
		{h.As("script"), "as", "script"},
		{h.Nonce("abc"), "nonce", "abc"},
		{h.Width("100"), "width", "100"},
		{h.Height("200"), "height", "200"},
		{h.ViewBox("0 0 24 24"), "viewBox", "0 0 24 24"},
		{h.D("M0 0"), "d", "M0 0"},
		{h.Fill("none"), "fill", "none"},
		{h.Stroke("red"), "stroke", "red"},
		{h.StrokeWidth("2"), "stroke-width", "2"},
		{h.CX("1"), "cx", "1"},
		{h.CY("2"), "cy", "2"},
		{h.R("3"), "r", "3"},
		{h.X("4"), "x", "4"},
		{h.Y("5"), "y", "5"},
		{h.X1("6"), "x1", "6"},
		{h.Y1("7"), "y1", "7"},
		{h.X2("8"), "x2", "8"},
		{h.Y2("9"), "y2", "9"},
		{h.Points("0,0 1,1"), "points", "0,0 1,1"},
		{h.ColSpan(2), "colspan", "2"},
		{h.RowSpan(3), "rowspan", "3"},
		{h.AutoComplete("off"), "autocomplete", "off"},
		{h.TitleAttr("tip"), "title", "tip"},
		{h.Download("f.txt"), "download", "f.txt"},
		{h.Attr("custom", "val"), "custom", "val"},
	}
	for _, tc := range attrs {
		a := tc.item.(view.Attr)
		if a.Name != tc.name || a.Value != tc.val {
			t.Fatalf("got (%q, %q), want (%q, %q)", a.Name, a.Value, tc.name, tc.val)
		}
	}

	// Dynamic & boolean attrs
	sigStr := rx.New("javascript:bad")
	dynURL := h.BindAttr("href", sigStr.Get).(view.DynamicAttr)
	if got := dynURL.Eval(nil); got != "about:blank" {
		t.Fatalf("got %q, want %q", got, "about:blank")
	}
	sigStr.Set("https://good.dev")
	if got := dynURL.Eval(nil); got != "https://good.dev" {
		t.Fatalf("got %q, want %q", got, "https://good.dev")
	}
	dynPlain := h.BindAttr("data-x", sigStr.Get).(view.DynamicAttr)
	if got := dynPlain.Eval(nil); got != "https://good.dev" {
		t.Fatalf("got %q, want %q", got, "https://good.dev")
	}
	dynSrcset := h.BindAttr("srcset", func(*rx.Track) string {
		return "ok.png 1x, javascript:alert(1) 2x"
	}).(view.DynamicAttr)
	if got := dynSrcset.Eval(nil); got != "ok.png 1x" {
		t.Fatalf("got srcset %q, want %q", got, "ok.png 1x")
	}
	dynAnimTo := h.BindAttr("to", func(*rx.Track) string {
		return "javascript:alert(1)"
	}).(view.DynamicAttr)
	if got := dynAnimTo.Eval(nil); got != "about:blank" {
		t.Fatalf("got anim to %q, want %q", got, "about:blank")
	}
	if h.BindAttr("data-x", nil) != nil || h.BindBoolAttr("disabled", nil) != nil {
		t.Fatalf("nil getter should return nil")
	}

	sigBool := rx.New(true)
	boolCases := []struct {
		static h.Item
		dyn    h.Item
		name   string
	}{
		{h.Disabled(true), h.DisabledIf(sigBool.Get), "disabled"},
		{h.Checked(true), h.CheckedIf(sigBool.Get), "checked"},
		{h.Selected(true), h.SelectedIf(sigBool.Get), "selected"},
		{h.ReadOnly(true), h.ReadOnlyIf(sigBool.Get), "readonly"},
		{h.Required(true), h.RequiredIf(sigBool.Get), "required"},
		{h.Hidden(true), h.HiddenIf(sigBool.Get), "hidden"},
		{h.Open(true), h.OpenIf(sigBool.Get), "open"},
		{h.Multiple(true), h.MultipleIf(sigBool.Get), "multiple"},
	}
	for _, tc := range boolCases {
		sa := tc.static.(view.Attr)
		da := tc.dyn.(view.DynamicBoolAttr)
		if sa.Name != tc.name || !sa.Bool || !sa.Set {
			t.Fatalf("static bool attr %s mismatch: %+v", tc.name, sa)
		}
		if da.Name != tc.name || !da.Eval(nil) {
			t.Fatalf("dynamic bool attr %s mismatch", tc.name)
		}
	}
}

func TestBindingsAndRefs(t *testing.T) {
	if h.BindValue(nil) != nil || h.BindChecked(nil) != nil || h.BindSelect(nil) != nil {
		t.Fatalf("nil signal bindings must return nil")
	}

	sv := rx.New("a")
	sc := rx.New(true)
	ss := rx.New("opt1")

	bv := h.BindValue(sv).(view.BindValueItem)
	bc := h.BindChecked(sc).(view.BindCheckedItem)
	bs := h.BindSelect(ss).(view.BindSelectItem)

	if bv.Read(nil) != "a" || bv.Peek() != "a" {
		t.Fatalf("BindValue initial mismatch")
	}
	bv.Write("b")
	if sv.Peek() != "b" {
		t.Fatalf("got %q, want %q", sv.Peek(), "b")
	}

	if !bc.Read(nil) || !bc.Peek() {
		t.Fatalf("BindChecked initial mismatch")
	}
	bc.Write(false)
	if sc.Peek() {
		t.Fatalf("got true, want false")
	}

	if bs.Read(nil) != "opt1" || bs.Peek() != "opt1" {
		t.Fatalf("BindSelect initial mismatch")
	}
	bs.Write("opt2")
	if ss.Peek() != "opt2" {
		t.Fatalf("got %q, want %q", ss.Peek(), "opt2")
	}

	// ElRef nil & unmounted safety
	var nilRef *h.ElRef
	nilRef.Focus()
	nilRef.Blur()
	nilRef.ScrollIntoView(h.ScrollOpts{})
	nilRef.ShowModal()
	nilRef.Close()
	nilRef.Select()
	if nilRef.IsConnected() {
		t.Fatalf("nil ref should not be connected")
	}
	if r := nilRef.BoundingRect(); r != (h.Rect{}) {
		t.Fatalf("got %+v, want zero Rect", r)
	}

	ref := &h.ElRef{}
	ref.Focus()
	if ref.IsConnected() {
		t.Fatalf("unmounted ref should not be connected")
	}
	if h.Ref(nil) != nil || h.OnMount(nil) != nil {
		t.Fatalf("Ref(nil) and OnMount(nil) should return nil")
	}

	mh := &mockHandle{
		connected: true,
		rect:      h.Rect{Top: 10, Left: 20, Width: 100, Height: 50},
	}
	rb := h.Ref(ref).(view.RefBinding)
	rb.Bind(mh)
	ref.Focus()
	ref.Blur()
	ref.ScrollIntoView(h.ScrollOpts{Behavior: "smooth"})
	ref.ShowModal()
	ref.Close()
	ref.Select()
	if !ref.IsConnected() || ref.BoundingRect() != mh.rect {
		t.Fatalf("mounted ref mismatch")
	}
	if !mh.focused || !mh.blurred || !mh.modalShown || !mh.closed || !mh.selected || mh.scrolled.Behavior != "smooth" {
		t.Fatalf("mockHandle methods not invoked: %+v", mh)
	}
	rb.Bind(nil)
	if ref.IsConnected() {
		t.Fatalf("unbound ref should not be connected")
	}

	var mountedRef *h.ElRef
	om := h.OnMount(func(_ context.Context, el *h.ElRef) {
		mountedRef = el
	}).(view.MountHook)
	om.Fn(context.Background(), mh)
	if mountedRef == nil || !mountedRef.IsConnected() {
		t.Fatalf("OnMount did not bind ElRef")
	}
}

func TestEvents(t *testing.T) {
	if h.On("", func(h.Event) {}) != nil || h.On("click", nil) != nil {
		t.Fatalf("empty name or nil fn should return nil")
	}

	prevented := false
	stopped := false
	ev := h.NewEvent(view.EventData{
		Value:            "val",
		Checked:          true,
		Key:              "Enter",
		Code:             "Enter",
		CtrlKey:          true,
		MetaKey:          true,
		ShiftKey:         true,
		AltKey:           true,
		Button:           1,
		ClientX:          12.5,
		ClientY:          34.5,
		DefaultPrevented: true,
		PreventFn:        func() { prevented = true },
		StopFn:           func() { stopped = true },
	})
	if ev.Value() != "val" || !ev.Checked() || ev.Key() != "Enter" || ev.Code() != "Enter" ||
		!ev.CtrlKey() || !ev.MetaKey() || !ev.ShiftKey() || !ev.AltKey() ||
		ev.Button() != 1 || ev.ClientX() != 12.5 || ev.ClientY() != 34.5 || !ev.DefaultPrevented() {
		t.Fatalf("Event accessors mismatch")
	}
	ev.PreventDefault()
	ev.StopPropagation()
	if !prevented || !stopped {
		t.Fatalf("PreventDefault/StopPropagation not forwarded")
	}

	// Submit defaults to Prevent=true; On("submit", ..., Prevent()) / AllowDefault()
	subDefault := h.Submit(func() {}).(view.EventHandler)
	if !subDefault.Prevent || subDefault.Event != "submit" {
		t.Fatalf("Submit should default Prevent=true")
	}
	subAllowed := h.On("submit", func(h.Event) {}, h.Prevent(), h.AllowDefault()).(view.EventHandler)
	if subAllowed.Prevent {
		t.Fatalf("On submit with AllowDefault should have Prevent=false")
	}

	var gotVal string
	click := h.On("click", func(e h.Event) { gotVal = e.Value() },
		h.Prevent(), h.Stop(), h.Passive(), h.Capture(),
		h.Debounce(50*time.Millisecond), h.Throttle(20*time.Millisecond),
	).(view.EventHandler)
	if !click.Prevent || !click.Stop || !click.Passive || !click.Capture ||
		click.Debounce != 50*time.Millisecond || click.Throttle != 20*time.Millisecond {
		t.Fatalf("EventHandler options mismatch: %+v", click)
	}
	click.Fn(view.EventData{Value: "clicked"})
	if gotVal != "clicked" {
		t.Fatalf("got %q, want %q", gotVal, "clicked")
	}

	// Smoke-check all named event helpers
	named := []struct {
		item h.Item
		ev   string
	}{
		{h.OnChange(func(h.Event) {}), "change"},
		{h.OnInput(func(h.Event) {}), "input"},
		{h.OnKeyDown(func(h.Event) {}), "keydown"},
		{h.OnKeyUp(func(h.Event) {}), "keyup"},
		{h.OnFocus(func(h.Event) {}), "focus"},
		{h.OnBlur(func(h.Event) {}), "blur"},
		{h.OnPointerDown(func(h.Event) {}), "pointerdown"},
		{h.OnPointerMove(func(h.Event) {}), "pointermove"},
		{h.OnPointerUp(func(h.Event) {}), "pointerup"},
		{h.OnClose(func(h.Event) {}), "close"},
		{h.OnDrop(func(h.Event) {}), "drop"},
		{h.OnPaste(func(h.Event) {}), "paste"},
		{h.OnLoad(func(h.Event) {}), "load"},
		{h.OnError(func(h.Event) {}), "error"},
	}
	for _, tc := range named {
		eh := tc.item.(view.EventHandler)
		if eh.Event != tc.ev {
			t.Fatalf("got event %q, want %q", eh.Event, tc.ev)
		}
	}
}

func TestControlFlow(t *testing.T) {
	ctx, owner := rx.NewRootContext(context.Background())
	defer owner.Dispose()

	// If / IfElse / Unless
	flag := rx.New(true)
	ifNode := h.If(flag.Get, func(context.Context) h.Node { return h.T("yes") }).(*view.CondNode)
	unlessNode := h.Unless(flag.Get, func(context.Context) h.Node { return h.T("no") }).(*view.CondNode)
	if !ifNode.When(nil) || unlessNode.When(nil) {
		t.Fatalf("If/Unless mismatch for true")
	}
	flag.Set(false)
	if ifNode.When(nil) || !unlessNode.When(nil) {
		t.Fatalf("If/Unless mismatch for false")
	}
	if _, ok := h.IfElse(nil, nil, nil).(view.NoneNode); !ok {
		t.Fatalf("IfElse(nil, nil, nil) should return NoneNode")
	}

	// Maybe[T]
	ptrSig := rx.NewEqual[*string](nil, func(a, b *string) bool { return a == b })
	var capturedRead rx.Read[string]
	maybeNode := h.Maybe(ptrSig.Get, func(_ context.Context, v rx.Read[string]) h.Node {
		capturedRead = v
		return h.BindText(v.Get)
	}).(*view.CondNode)

	if maybeNode.When(nil) {
		t.Fatalf("Maybe should be false for nil")
	}
	s1 := "first"
	ptrSig.Set(&s1)
	if !maybeNode.When(nil) {
		t.Fatalf("Maybe should be true for non-nil")
	}
	maybeNode.Then(ctx)
	if capturedRead.Peek() != "first" {
		t.Fatalf("got %q, want %q", capturedRead.Peek(), "first")
	}
	s2 := "second"
	ptrSig.Set(&s2)
	if !maybeNode.When(nil) || capturedRead.Peek() != "second" {
		t.Fatalf("Maybe should stay mounted and read updated value %q", capturedRead.Peek())
	}
	ptrSig.Set(nil)
	if maybeNode.When(nil) {
		t.Fatalf("Maybe should be false when reset to nil")
	}

	// Switch
	tab := rx.New("a")
	sw := h.Switch(tab.Get,
		h.Case("a", func(context.Context) h.Node { return h.T("A") }),
		h.CaseAny([]string{"b", "c"}, func(context.Context) h.Node { return h.T("BC") }),
		h.Default[string](func(context.Context) h.Node { return h.T("DEF") }),
	).(*view.SwitchNode)
	if idx, _ := sw.Eval(nil); idx != 0 {
		t.Fatalf("got branch %d, want 0", idx)
	}
	tab.Set("c")
	if idx, _ := sw.Eval(nil); idx != 1 {
		t.Fatalf("got branch %d, want 1", idx)
	}
	tab.Set("z")
	if idx, _ := sw.Eval(nil); idx != 2 {
		t.Fatalf("got branch %d, want 2", idx)
	}

	// For with rx.KeyedList: row update must NOT re-run list
	type rowItem struct {
		ID   int
		Name string
	}
	kl := rx.NewKeyedList([]rowItem{{1, "one"}, {2, "two"}}, func(r rowItem) int { return r.ID })
	forNode := h.For(kl, func(_ context.Context, item rx.Read[rowItem], idx rx.Read[int]) h.Node {
		return h.T(item.Peek().Name)
	}).(*view.ForNode)

	listRuns := 0
	var rows []view.ForRow
	rx.WatchSync(ctx, func(tr *rx.Track) {
		listRuns++
		rows = forNode.Rows(tr)
	})
	if listRuns != 1 || len(rows) != 2 || rows[0].Key != "1" || rows[1].Key != "2" {
		t.Fatalf("initial For mismatch: runs=%d len=%d", listRuns, len(rows))
	}
	kl.UpdateKey(1, func(r *rowItem) { r.Name = "ONE" })
	if listRuns != 1 {
		t.Fatalf("row update should not re-run For list, got runs=%d", listRuns)
	}
	kl.Append(rowItem{3, "three"})
	if listRuns != 2 || len(rows) != 3 {
		t.Fatalf("append should re-run For list once, got runs=%d len=%d", listRuns, len(rows))
	}

	// ForSlice
	sliceSig := rx.NewEqual([]rowItem{{10, "ten"}, {20, "twenty"}}, nil)
	fsNode := h.ForSlice(sliceSig.Get, func(r rowItem) int { return r.ID }, func(a, b rowItem) bool { return a == b },
		func(_ context.Context, item rx.Read[rowItem], idx rx.Read[int]) h.Node {
			return h.T(item.Peek().Name)
		}).(*view.ForNode)
	fsRows := fsNode.Rows(nil)
	if len(fsRows) != 2 || fsRows[0].Key != "10" || fsRows[1].Key != "20" {
		t.Fatalf("ForSlice initial mismatch: %+v", fsRows)
	}
	sliceSig.Set([]rowItem{{20, "twenty-updated"}})
	fsRows = fsNode.Rows(nil)
	if len(fsRows) != 1 || fsRows[0].Key != "20" {
		t.Fatalf("ForSlice update mismatch: %+v", fsRows)
	}
	// ForSlice duplicate-key panic/skip behavior is verified in h_dev_test.go / h_prod_test.go.

	// Await / Suspense / ErrorBoundary / Portal
	res := rx.NewResource(ctx, nil, rx.WithInitial("loaded"))
	aw := h.Await(res, func(_ context.Context, v rx.Read[string]) h.Node {
		return h.T(v.Peek())
	}).(*view.AwaitNode)
	ready, err, node := aw.Poll(ctx, nil)
	if !ready || err != nil || node.(view.TextNode).Content != "loaded" {
		t.Fatalf("Await ready mismatch: ready=%v err=%v node=%#v", ready, err, node)
	}

	resErr := rx.NewResource(ctx, func(context.Context) (string, error) {
		return "", errors.New("boom")
	})
	// Wait deterministically for async resource error via Watch + channel
	errDone := make(chan struct{})
	rx.WatchSync(ctx, func(tr *rx.Track) {
		if resErr.Err(tr) != nil {
			select {
			case <-errDone:
			default:
				close(errDone)
			}
		}
	})
	<-errDone
	awErr := h.Await(resErr, func(_ context.Context, v rx.Read[string]) h.Node {
		return h.T(v.Peek())
	}).(*view.AwaitNode)
	ready, err, _ = awErr.Poll(ctx, nil)
	if ready || err == nil {
		t.Fatalf("Await error mismatch: ready=%v err=%v", ready, err)
	}

	susp := h.Suspense(nil, func(context.Context) h.Node { return h.T("ok") }).(*view.SuspenseNode)
	if _, ok := susp.Fallback.(view.NoneNode); !ok {
		t.Fatalf("Suspense(nil) should default fallback to NoneNode")
	}
	eb := h.ErrorBoundary(func(error, func()) h.Node { return h.T("err") }, func(context.Context) h.Node { return h.T("ok") }).(*view.ErrorBoundaryNode)
	if eb.Fallback == nil || eb.Child == nil {
		t.Fatalf("ErrorBoundary fields should be set")
	}
	portal := h.Portal("#modal-root", func(context.Context) h.Node { return h.T("hi") }).(*view.PortalNode)
	if portal.TargetSelector != "#modal-root" {
		t.Fatalf("got %q, want %q", portal.TargetSelector, "#modal-root")
	}
}

func TestKeyString(t *testing.T) {
	if got := h.KeyString("abc"); got != "abc" {
		t.Fatalf("got %q, want %q", got, "abc")
	}
	if got := h.KeyString(int(-5)); got != "-5" {
		t.Fatalf("got %q, want %q", got, "-5")
	}
	if got := h.KeyString(int64(64)); got != "64" {
		t.Fatalf("got %q, want %q", got, "64")
	}
	if got := h.KeyString(int32(32)); got != "32" {
		t.Fatalf("got %q, want %q", got, "32")
	}
	if got := h.KeyString(int16(16)); got != "16" {
		t.Fatalf("got %q, want %q", got, "16")
	}
	if got := h.KeyString(int8(8)); got != "8" {
		t.Fatalf("got %q, want %q", got, "8")
	}
	if got := h.KeyString(uint(1)); got != "1" {
		t.Fatalf("got %q, want %q", got, "1")
	}
	if got := h.KeyString(uint64(64)); got != "64" {
		t.Fatalf("got %q, want %q", got, "64")
	}
	if got := h.KeyString(uint32(32)); got != "32" {
		t.Fatalf("got %q, want %q", got, "32")
	}
	if got := h.KeyString(uint16(16)); got != "16" {
		t.Fatalf("got %q, want %q", got, "16")
	}
	if got := h.KeyString(uint8(8)); got != "8" {
		t.Fatalf("got %q, want %q", got, "8")
	}
	if got := h.KeyString(uintptr(99)); got != "99" {
		t.Fatalf("got %q, want %q", got, "99")
	}
	if got := h.KeyString(true); got != "true" {
		t.Fatalf("got %q, want %q", got, "true")
	}
	if got := h.KeyString(false); got != "false" {
		t.Fatalf("got %q, want %q", got, "false")
	}
	if got := h.KeyString(1.5); got != "1.5" {
		t.Fatalf("got %q, want %q", got, "1.5")
	}
	if got := h.KeyString(float32(2.5)); got != "2.5" {
		t.Fatalf("got %q, want %q", got, "2.5")
	}
	if got := h.KeyString(customStringer{id: "x"}); got != "custom:x" {
		t.Fatalf("got %q, want %q", got, "custom:x")
	}
	if got := h.KeyString(struct{ A int }{A: 1}); got != "" {
		t.Fatalf("got %q, want %q", got, "")
	}
}
