package tw

import (
	"strconv"

	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
)

// Use compiles one or more typed CSS rules into a static, content-hashed
// h.Item. It is shorthand for css.Style(rules...).
func Use(rules ...css.Rule) h.Item {
	return css.Style(rules...)
}

// When creates a reactive conditional style item targeting @layer fw-when
// (and @layer fw-when-state / @layer fw-disabled for nested variants).
// It is shorthand for css.When(cond, rules...).
func When(cond rx.Getter[bool], rules ...css.Rule) h.Item {
	return css.When(cond, rules...)
}

// Responsive media-query wrappers matching standard Tailwind breakpoints.

// Sm applies rules at the Tailwind sm breakpoint (min-width 640px).
func Sm(rules ...css.Rule) css.Rule { return css.Media("(min-width: 640px)", rules...) }

// Md applies rules at the Tailwind md breakpoint (min-width 768px).
func Md(rules ...css.Rule) css.Rule { return css.Media("(min-width: 768px)", rules...) }

// Lg applies rules at the Tailwind lg breakpoint (min-width 1024px).
func Lg(rules ...css.Rule) css.Rule { return css.Media("(min-width: 1024px)", rules...) }

// Xl applies rules at the Tailwind xl breakpoint (min-width 1280px).
func Xl(rules ...css.Rule) css.Rule { return css.Media("(min-width: 1280px)", rules...) }

// Xl2 applies rules at the Tailwind 2xl breakpoint (min-width 1536px).
func Xl2(rules ...css.Rule) css.Rule { return css.Media("(min-width: 1536px)", rules...) }

// Pseudo-class and color-scheme variant wrappers re-exported from package css.

// Hover applies rules while the element is hovered.
func Hover(rules ...css.Rule) css.Rule { return css.Hover(rules...) }

// Focus applies rules while the element is focused.
func Focus(rules ...css.Rule) css.Rule { return css.Focus(rules...) }

// FocusVisible applies rules while the element has keyboard focus-visible.
func FocusVisible(rules ...css.Rule) css.Rule { return css.FocusVisible(rules...) }

// Active applies rules while the element is being activated.
func Active(rules ...css.Rule) css.Rule { return css.Active(rules...) }

// Disabled applies rules while the element is disabled.
func Disabled(rules ...css.Rule) css.Rule { return css.Disabled(rules...) }

// Dark applies rules under the dark color scheme.
func Dark(rules ...css.Rule) css.Rule { return css.Dark(rules...) }

// ARIA attribute state variant wrappers built on css.AttrSel.

// AriaExpanded applies rules when aria-expanded is "true".
func AriaExpanded(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-expanded="true"`, rules...) }

// AriaSelected applies rules when aria-selected is "true".
func AriaSelected(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-selected="true"`, rules...) }

// AriaDisabled applies rules when aria-disabled is "true".
func AriaDisabled(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-disabled="true"`, rules...) }

// AriaChecked applies rules when aria-checked is "true".
func AriaChecked(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-checked="true"`, rules...) }

// AriaCurrent applies rules when aria-current is "page".
func AriaCurrent(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-current="page"`, rules...) }

// AriaPressed applies rules when aria-pressed is "true".
func AriaPressed(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-pressed="true"`, rules...) }

// AriaBusy applies rules when aria-busy is "true".
func AriaBusy(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-busy="true"`, rules...) }

// AriaHidden applies rules when aria-hidden is "true".
func AriaHidden(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-hidden="true"`, rules...) }

// AriaReadOnly applies rules when aria-readonly is "true".
func AriaReadOnly(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-readonly="true"`, rules...) }

// AriaRequired applies rules when aria-required is "true".
func AriaRequired(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-required="true"`, rules...) }

// AriaInvalid applies rules when aria-invalid is "true".
func AriaInvalid(rules ...css.Rule) css.Rule { return css.AttrSel(`aria-invalid="true"`, rules...) }

// Space converts Tailwind spacing units to a css.Length on the 0.25rem scale
// (e.g. Space(0) == "0", Space(4) == "1rem", Space(0.5) == "0.125rem").
func Space(units float64) css.Length {
	if units == 0 {
		return css.Zero
	}
	return css.Rem(units * 0.25)
}

// Spacing & sizing rule constructors on the Tailwind 0.25rem scale.

// P sets padding on all sides to n on the spacing scale.
func P(n float64) css.Rule { return css.Padding(Space(n)) }

// Px sets left and right padding to n on the spacing scale.
func Px(n float64) css.Rule { return css.PaddingX(Space(n)) }

// Py sets top and bottom padding to n on the spacing scale.
func Py(n float64) css.Rule { return css.PaddingY(Space(n)) }

// Pt sets top padding to n on the spacing scale.
func Pt(n float64) css.Rule { return css.PaddingTop(Space(n)) }

// Pr sets right padding to n on the spacing scale.
func Pr(n float64) css.Rule { return css.PaddingRight(Space(n)) }

// Pb sets bottom padding to n on the spacing scale.
func Pb(n float64) css.Rule { return css.PaddingBottom(Space(n)) }

// Pl sets left padding to n on the spacing scale.
func Pl(n float64) css.Rule { return css.PaddingLeft(Space(n)) }

// M sets margin on all sides to n on the spacing scale.
func M(n float64) css.Rule { return css.Margin(Space(n)) }

// Mx sets left and right margin to n on the spacing scale.
func Mx(n float64) css.Rule { return css.MarginX(Space(n)) }

// My sets top and bottom margin to n on the spacing scale.
func My(n float64) css.Rule { return css.MarginY(Space(n)) }

// Mt sets top margin to n on the spacing scale.
func Mt(n float64) css.Rule { return css.RawDecl("margin-top", string(Space(n))) }

// Mr sets right margin to n on the spacing scale.
func Mr(n float64) css.Rule { return css.RawDecl("margin-right", string(Space(n))) }

// Mb sets bottom margin to n on the spacing scale.
func Mb(n float64) css.Rule { return css.RawDecl("margin-bottom", string(Space(n))) }

// Ml sets left margin to n on the spacing scale.
func Ml(n float64) css.Rule { return css.RawDecl("margin-left", string(Space(n))) }

// Gap sets the gap between grid or flex items to n on the spacing scale.
func Gap(n float64) css.Rule { return css.Gap(Space(n)) }

// W sets width to n on the spacing scale.
func W(n float64) css.Rule { return css.Width(Space(n)) }

// H sets height to n on the spacing scale.
func H(n float64) css.Rule { return css.Height(Space(n)) }

// Grid & stacking constructors.

// GridCols sets n equal grid columns; see css.GridCols.
func GridCols(n int) css.Rule { return css.GridCols(n) }

// ColSpan sets grid-column to "span N / span N". Values below 1 clamp to 1.
func ColSpan(n int) css.Rule {
	if n < 1 {
		n = 1
	}
	s := strconv.Itoa(n)
	return css.RawDecl("grid-column", "span "+s+" / span "+s)
}

// Z sets z-index to n.
func Z(n int) css.Rule { return css.ZIndex(n) }

// Color rule constructors. Each accepts either a Tailwind palette name (with
// optional "/N" opacity suffix, e.g. "blue-600/80") or any validated CSS color
// string (e.g. tw.Blue600, "#2563eb", "rgb(...)").
func resolveColorArg(color string) string {
	if c, ok := LookupColor(color); ok {
		return c
	}
	return color
}

// Bg sets the background color from a palette name or CSS color.
func Bg(color string) css.Rule { return css.Bg(resolveColorArg(color)) }

// TextColor sets the text color from a palette name or CSS color.
func TextColor(color string) css.Rule { return css.Color(resolveColorArg(color)) }

// BorderColor sets the border color from a palette name or CSS color.
func BorderColor(color string) css.Rule { return css.BorderColor(resolveColorArg(color)) }

const (
	gradientStopsExpr    = "var(--tw-gradient-via-stops, var(--tw-gradient-from, transparent), var(--tw-gradient-to, transparent))"
	gradientViaStopsExpr = "var(--tw-gradient-from, transparent), var(--tw-gradient-via), var(--tw-gradient-to, transparent)"
)

func gradientFromRule(col string) css.Rule {
	return css.Style(
		css.RawDecl("--tw-gradient-from", col),
		css.RawDecl("--tw-gradient-stops", gradientStopsExpr),
	)
}

func gradientViaRule(col string) css.Rule {
	return css.Style(
		css.RawDecl("--tw-gradient-via", col),
		css.RawDecl("--tw-gradient-via-stops", gradientViaStopsExpr),
		css.RawDecl("--tw-gradient-stops", gradientStopsExpr),
	)
}

func gradientToRule(col string) css.Rule {
	return css.Style(
		css.RawDecl("--tw-gradient-to", col),
		css.RawDecl("--tw-gradient-stops", gradientStopsExpr),
	)
}

// Gradient color stop constructors. Each accepts either a Tailwind palette name
// (with optional "/N" opacity suffix, e.g. "blue-500/80") or any validated CSS
// color string. Stops compose in any order via standard --tw-gradient-* custom
// properties.

// From sets the gradient start color from a palette name or CSS color.
func From(color string) css.Rule { return gradientFromRule(resolveColorArg(color)) }

// Via sets the gradient middle color from a palette name or CSS color.
func Via(color string) css.Rule { return gradientViaRule(resolveColorArg(color)) }

// To sets the gradient end color from a palette name or CSS color.
func To(color string) css.Rule { return gradientToRule(resolveColorArg(color)) }

// Opacity sets CSS opacity from an integer percentage in [0, 100].
func Opacity(pct int) css.Rule {
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	return css.Opacity(float64(pct) / 100.0)
}

// Duration sets transition-duration in milliseconds.
func Duration(ms int) css.Rule {
	if ms < 0 {
		ms = 0
	}
	return css.RawDecl("transition-duration", strconv.Itoa(ms)+"ms")
}

// Prebuilt spacing and sizing rules.
var (
	P0  css.Rule = P(0)
	P1  css.Rule = P(1)
	P2  css.Rule = P(2)
	P3  css.Rule = P(3)
	P4  css.Rule = P(4)
	P5  css.Rule = P(5)
	P6  css.Rule = P(6)
	P7  css.Rule = P(7)
	P8  css.Rule = P(8)
	P9  css.Rule = P(9)
	P10 css.Rule = P(10)
	P11 css.Rule = P(11)
	P12 css.Rule = P(12)

	Px0 css.Rule = Px(0)
	Px1 css.Rule = Px(1)
	Px2 css.Rule = Px(2)
	Px3 css.Rule = Px(3)
	Px4 css.Rule = Px(4)
	Px5 css.Rule = Px(5)
	Px6 css.Rule = Px(6)
	Px7 css.Rule = Px(7)
	Px8 css.Rule = Px(8)

	Py0 css.Rule = Py(0)
	Py1 css.Rule = Py(1)
	Py2 css.Rule = Py(2)
	Py3 css.Rule = Py(3)
	Py4 css.Rule = Py(4)
	Py5 css.Rule = Py(5)
	Py6 css.Rule = Py(6)

	M0     css.Rule = M(0)
	M1     css.Rule = M(1)
	M2     css.Rule = M(2)
	M3     css.Rule = M(3)
	M4     css.Rule = M(4)
	M6     css.Rule = M(6)
	M8     css.Rule = M(8)
	MAuto  css.Rule = css.MarginAuto()
	MxAuto css.Rule = css.MarginX(css.Auto)

	Gap0 css.Rule = Gap(0)
	Gap1 css.Rule = Gap(1)
	Gap2 css.Rule = Gap(2)
	Gap3 css.Rule = Gap(3)
	Gap4 css.Rule = Gap(4)
	Gap5 css.Rule = Gap(5)
	Gap6 css.Rule = Gap(6)
	Gap7 css.Rule = Gap(7)
	Gap8 css.Rule = Gap(8)

	WFull      css.Rule = css.WidthFull()
	WScreen    css.Rule = css.Width(css.Vw(100))
	HFull      css.Rule = css.HeightFull()
	HScreen    css.Rule = css.Height(css.Vh(100))
	MinHScreen css.Rule = css.MinHeightScreen()
)

// Layout, Flexbox, Grid, Positioning & Overflow rules.
var (
	Block       css.Rule = css.DisplayBlock()
	InlineBlock css.Rule = css.RawDecl("display", "inline-block")
	Inline      css.Rule = css.RawDecl("display", "inline")
	Flex        css.Rule = css.DisplayFlex()
	InlineFlex  css.Rule = css.DisplayInlineFlex()
	Grid        css.Rule = css.DisplayGrid()
	Hidden      css.Rule = css.DisplayNone()

	FlexRow  css.Rule = css.FlexRow()
	FlexCol  css.Rule = css.FlexCol()
	FlexWrap css.Rule = css.FlexWrap()
	Flex1    css.Rule = css.Flex1()
	FlexNone css.Rule = css.RawDecl("flex", "none")
	Grow     css.Rule = css.RawDecl("flex-grow", "1")
	Shrink0  css.Rule = css.RawDecl("flex-shrink", "0")

	ItemsStart   css.Rule = css.ItemsStart()
	ItemsCenter  css.Rule = css.ItemsCenter()
	ItemsEnd     css.Rule = css.ItemsEnd()
	ItemsStretch css.Rule = css.RawDecl("align-items", "stretch")

	JustifyStart   css.Rule = css.JustifyStart()
	JustifyCenter  css.Rule = css.JustifyCenter()
	JustifyEnd     css.Rule = css.JustifyEnd()
	JustifyBetween css.Rule = css.JustifyBetween()
	JustifyAround  css.Rule = css.RawDecl("justify-content", "space-around")
	JustifyEvenly  css.Rule = css.RawDecl("justify-content", "space-evenly")

	ColSpanFull css.Rule = css.RawDecl("grid-column", "1 / -1")

	Relative css.Rule = css.Position("relative")
	Absolute css.Rule = css.Position("absolute")
	Fixed    css.Rule = css.Position("fixed")
	Sticky   css.Rule = css.Position("sticky")
	Inset0   css.Rule = css.RawDecl("inset", "0")

	OverflowHidden css.Rule = css.Overflow("hidden")
	OverflowAuto   css.Rule = css.Overflow("auto")
	OverflowScroll css.Rule = css.Overflow("scroll")
)

// Typography rules.
var (
	TextXS   css.Rule = css.FontSizeXS()
	TextSM   css.Rule = css.FontSizeSM()
	TextBase css.Rule = css.FontSizeBase()
	TextLG   css.Rule = css.FontSizeLG()
	TextXL   css.Rule = css.FontSizeXL()
	Text2XL  css.Rule = css.FontSize2XL()
	Text3XL  css.Rule = css.FontSize3XL()
	Text4XL  css.Rule = css.FontSize4XL()
	Text5XL  css.Rule = css.FontSize5XL()

	FontNormal   css.Rule = css.FontNormal()
	FontMedium   css.Rule = css.FontMedium()
	FontSemibold css.Rule = css.FontSemibold()
	FontBold     css.Rule = css.FontBold()
	FontMono     css.Rule = css.FontMono()
	FontSans     css.Rule = css.FontSans()

	TextLeft   css.Rule = css.TextAlign("left")
	TextCenter css.Rule = css.TextAlign("center")
	TextRight  css.Rule = css.TextAlign("right")

	Underline   css.Rule = css.TextDecoration("underline")
	NoUnderline css.Rule = css.TextDecoration("none")
	Uppercase   css.Rule = css.RawDecl("text-transform", "uppercase")
	Lowercase   css.Rule = css.RawDecl("text-transform", "lowercase")
	Capitalize  css.Rule = css.RawDecl("text-transform", "capitalize")
	Truncate    css.Rule = css.Style(
		css.Overflow("hidden"),
		css.RawDecl("text-overflow", "ellipsis"),
		css.WhiteSpace("nowrap"),
	)

	LeadingNone    css.Rule = css.LineHeight("1")
	LeadingTight   css.Rule = css.LineHeight("1.25")
	LeadingNormal  css.Rule = css.LineHeight("1.5")
	LeadingRelaxed css.Rule = css.LineHeight("1.625")

	TrackingTight  css.Rule = css.RawDecl("letter-spacing", "-0.025em")
	TrackingNormal css.Rule = css.RawDecl("letter-spacing", "0em")
	TrackingWide   css.Rule = css.RawDecl("letter-spacing", "0.025em")
)

// Common background and text color presets.
var (
	BgWhite       css.Rule = css.Bg(White)
	BgBlack       css.Rule = css.Bg(Black)
	BgTransparent css.Rule = css.Bg(Transparent)
	BgSlate50     css.Rule = css.Bg(Slate50)
	BgSlate100    css.Rule = css.Bg(Slate100)
	BgSlate800    css.Rule = css.Bg(Slate800)
	BgSlate900    css.Rule = css.Bg(Slate900)
	BgSlate950    css.Rule = css.Bg(Slate950)
	BgBlue600     css.Rule = css.Bg(Blue600)
	BgBlue700     css.Rule = css.Bg(Blue700)
	BgIndigo600   css.Rule = css.Bg(Indigo600)
	BgEmerald600  css.Rule = css.Bg(Emerald600)
	BgRose600     css.Rule = css.Bg(Rose600)
	BgAmber500    css.Rule = css.Bg(Amber500)

	// Background image and linear gradient direction rules.
	BgNone         css.Rule = css.RawDecl("background-image", "none")
	BgGradientToT  css.Rule = css.RawDecl("background-image", "linear-gradient(to top, var(--tw-gradient-stops))")
	BgGradientToTR css.Rule = css.RawDecl("background-image", "linear-gradient(to top right, var(--tw-gradient-stops))")
	BgGradientToR  css.Rule = css.RawDecl("background-image", "linear-gradient(to right, var(--tw-gradient-stops))")
	BgGradientToBR css.Rule = css.RawDecl("background-image", "linear-gradient(to bottom right, var(--tw-gradient-stops))")
	BgGradientToB  css.Rule = css.RawDecl("background-image", "linear-gradient(to bottom, var(--tw-gradient-stops))")
	BgGradientToBL css.Rule = css.RawDecl("background-image", "linear-gradient(to bottom left, var(--tw-gradient-stops))")
	BgGradientToL  css.Rule = css.RawDecl("background-image", "linear-gradient(to left, var(--tw-gradient-stops))")
	BgGradientToTL css.Rule = css.RawDecl("background-image", "linear-gradient(to top left, var(--tw-gradient-stops))")

	TextWhite      css.Rule = css.Color(White)
	TextBlack      css.Rule = css.Color(Black)
	TextSlate400   css.Rule = css.Color(Slate400)
	TextSlate500   css.Rule = css.Color(Slate500)
	TextSlate600   css.Rule = css.Color(Slate600)
	TextSlate700   css.Rule = css.Color(Slate700)
	TextSlate900   css.Rule = css.Color(Slate900)
	TextBlue600    css.Rule = css.Color(Blue600)
	TextEmerald600 css.Rule = css.Color(Emerald600)
	TextRose600    css.Rule = css.Color(Rose600)
)

// Borders, Radius, Shadows, Interactivity & Transition rules.
var (
	Border css.Rule = css.Style(
		css.BorderWidth(css.Px(1)),
		css.RawDecl("border-style", "solid"),
	)
	Border0 css.Rule = css.BorderWidth(css.Px(0))
	Border2 css.Rule = css.Style(
		css.BorderWidth(css.Px(2)),
		css.RawDecl("border-style", "solid"),
	)

	RoundedNone css.Rule = css.Radius(css.Px(0))
	RoundedSM   css.Rule = css.Radius(css.Rem(0.125))
	Rounded     css.Rule = css.Radius(css.Rem(0.25))
	RoundedMD   css.Rule = css.Radius(css.Rem(0.375))
	RoundedLG   css.Rule = css.Radius(css.Rem(0.5))
	RoundedXL   css.Rule = css.Radius(css.Rem(0.75))
	Rounded2XL  css.Rule = css.Radius(css.Rem(1))
	RoundedFull css.Rule = css.RadiusFull()

	ShadowNone css.Rule = css.Shadow("none")
	ShadowSM   css.Rule = css.Shadow("0 1px 2px 0 rgb(0 0 0 / 5%)")
	Shadow     css.Rule = css.Shadow("0 1px 3px 0 rgb(0 0 0 / 10%),0 1px 2px -1px rgb(0 0 0 / 10%)")
	ShadowMD   css.Rule = css.Shadow("0 4px 6px -1px rgb(0 0 0 / 10%),0 2px 4px -2px rgb(0 0 0 / 10%)")
	ShadowLG   css.Rule = css.Shadow("0 10px 15px -3px rgb(0 0 0 / 10%),0 4px 6px -4px rgb(0 0 0 / 10%)")
	ShadowXL   css.Rule = css.Shadow("0 20px 25px -5px rgb(0 0 0 / 10%),0 8px 10px -6px rgb(0 0 0 / 10%)")
	Shadow2XL  css.Rule = css.Shadow("0 25px 50px -12px rgb(0 0 0 / 25%)")

	CursorPointer     css.Rule = css.CursorPointer()
	CursorNotAllowed  css.Rule = css.CursorNotAllowed()
	SelectNone        css.Rule = css.UserSelect("none")
	PointerEventsNone css.Rule = css.PointerEvents("none")
	SrOnly            css.Rule = css.SROnly()

	TransitionAll       css.Rule = css.TransitionAll()
	TransitionColors    css.Rule = css.Transition("color,background-color,border-color,text-decoration-color,fill,stroke 150ms cubic-bezier(0.4,0,0.2,1)")
	TransitionTransform css.Rule = css.Transition("transform 150ms cubic-bezier(0.4,0,0.2,1)")
)

// Max-width & responsive container rules.
var (
	MaxWXS   css.Rule = css.MaxWidth(css.Rem(20))
	MaxWSM   css.Rule = css.MaxWidth(css.Rem(24))
	MaxWMD   css.Rule = css.MaxWidth(css.Rem(28))
	MaxWLG   css.Rule = css.MaxWidth(css.Rem(32))
	MaxWXL   css.Rule = css.MaxWidth(css.Rem(36))
	MaxW2XL  css.Rule = css.MaxWidth(css.Rem(42))
	MaxW4XL  css.Rule = css.MaxWidth(css.Rem(56))
	MaxW6XL  css.Rule = css.MaxWidth(css.Rem(72))
	MaxW7XL  css.Rule = css.MaxWidth(css.Rem(80))
	MaxWFull css.Rule = css.MaxWidth(css.Full)

	Container css.Rule = css.Style(
		css.WidthFull(),
		Sm(css.MaxWidth(css.Px(640))),
		Md(css.MaxWidth(css.Px(768))),
		Lg(css.MaxWidth(css.Px(1024))),
		Xl(css.MaxWidth(css.Px(1280))),
		Xl2(css.MaxWidth(css.Px(1536))),
	)
)
