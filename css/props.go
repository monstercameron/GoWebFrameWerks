package css

import (
	"strconv"
	"strings"
)

func propDecl(prop, val string) Rule {
	mustValidCSSValue(val)
	return declRule{prop: prop, val: val}
}

// Display helpers.

// DisplayFlex sets display to flex.
func DisplayFlex() Rule { return declRule{prop: "display", val: "flex"} }

// DisplayGrid sets display to grid.
func DisplayGrid() Rule { return declRule{prop: "display", val: "grid"} }

// DisplayBlock sets display to block.
func DisplayBlock() Rule { return declRule{prop: "display", val: "block"} }

// DisplayInlineFlex sets display to inline-flex.
func DisplayInlineFlex() Rule { return declRule{prop: "display", val: "inline-flex"} }

// DisplayNone sets display to none.
func DisplayNone() Rule { return declRule{prop: "display", val: "none"} }

// Flexbox & Grid helpers.

// FlexRow sets flex-direction to row.
func FlexRow() Rule { return declRule{prop: "flex-direction", val: "row"} }

// FlexCol sets flex-direction to column.
func FlexCol() Rule { return declRule{prop: "flex-direction", val: "column"} }

// FlexWrap sets flex-wrap to wrap.
func FlexWrap() Rule { return declRule{prop: "flex-wrap", val: "wrap"} }

// Flex1 sets flex to 1 1 0%.
func Flex1() Rule { return declRule{prop: "flex", val: "1 1 0%"} }

// ItemsCenter sets align-items to center.
func ItemsCenter() Rule { return declRule{prop: "align-items", val: "center"} }

// ItemsStart sets align-items to flex-start.
func ItemsStart() Rule { return declRule{prop: "align-items", val: "flex-start"} }

// ItemsEnd sets align-items to flex-end.
func ItemsEnd() Rule { return declRule{prop: "align-items", val: "flex-end"} }

// JustifyCenter sets justify-content to center.
func JustifyCenter() Rule { return declRule{prop: "justify-content", val: "center"} }

// JustifyBetween sets justify-content to space-between.
func JustifyBetween() Rule { return declRule{prop: "justify-content", val: "space-between"} }

// JustifyStart sets justify-content to flex-start.
func JustifyStart() Rule { return declRule{prop: "justify-content", val: "flex-start"} }

// JustifyEnd sets justify-content to flex-end.
func JustifyEnd() Rule { return declRule{prop: "justify-content", val: "flex-end"} }

// GridCols sets grid-template-columns to n equal columns, each at least 0 wide (n below 1 is treated as 1).
func GridCols(n int) Rule {
	if n < 1 {
		n = 1
	}
	return declRule{prop: "grid-template-columns", val: "repeat(" + strconv.Itoa(n) + ",minmax(0,1fr))"}
}

// GridRows sets grid-template-rows to n equal rows, each at least 0 tall (n below 1 is treated as 1).
func GridRows(n int) Rule {
	if n < 1 {
		n = 1
	}
	return declRule{prop: "grid-template-rows", val: "repeat(" + strconv.Itoa(n) + ",minmax(0,1fr))"}
}

// GridTrack represents a typed CSS Grid track sizing expression.
type GridTrack string

const (
	// AutoTrack represents the CSS grid track keyword auto.
	AutoTrack GridTrack = "auto"
	// MinContent represents the CSS grid track keyword min-content.
	MinContent GridTrack = "min-content"
	// MaxContent represents the CSS grid track keyword max-content.
	MaxContent GridTrack = "max-content"
)

func gridTrackFloat(n float64) string {
	if n < 0 {
		n = 0
	}
	return formatFloat(n)
}

func normalizeGridTrack(t GridTrack) string {
	s := strings.TrimSpace(string(t))
	if s == "" {
		return string(AutoTrack)
	}
	mustValidCSSValue(s)
	return s
}

// Fr returns a flexible CSS Grid track sized in fr units (e.g. Fr(1.5) -> "1.5fr").
// Non-finite and negative values are normalized to "0fr".
func Fr(n float64) GridTrack { return GridTrack(gridTrackFloat(n) + "fr") }

// PxTrack returns a fixed pixel CSS Grid track (e.g. PxTrack(240) -> "240px").
// Non-finite and negative values are normalized to "0px".
func PxTrack(n float64) GridTrack { return GridTrack(gridTrackFloat(n) + "px") }

// PercentTrack returns a percentage CSS Grid track (e.g. PercentTrack(50) -> "50%").
// Non-finite and negative values are normalized to "0%".
func PercentTrack(n float64) GridTrack { return GridTrack(gridTrackFloat(n) + "%") }

// MinMax returns a CSS minmax(min, max) GridTrack.
func MinMax(min, max GridTrack) GridTrack {
	return GridTrack("minmax(" + normalizeGridTrack(min) + ", " + normalizeGridTrack(max) + ")")
}

// Repeat returns a CSS repeat(count, track) GridTrack. Counts below 1 are clamped to 1.
func Repeat(count int, track GridTrack) GridTrack {
	if count < 1 {
		count = 1
	}
	return GridTrack("repeat(" + strconv.Itoa(count) + ", " + normalizeGridTrack(track) + ")")
}

// RepeatAutoFill returns a CSS repeat(auto-fill, minmax(min, max)) GridTrack.
func RepeatAutoFill(min, max GridTrack) GridTrack {
	return GridTrack("repeat(auto-fill, " + string(MinMax(min, max)) + ")")
}

// RepeatAutoFit returns a CSS repeat(auto-fit, minmax(min, max)) GridTrack.
func RepeatAutoFit(min, max GridTrack) GridTrack {
	return GridTrack("repeat(auto-fit, " + string(MinMax(min, max)) + ")")
}

func gridTrackRule(prop string, tracks []GridTrack) Rule {
	parts := make([]string, 0, len(tracks))
	for _, tr := range tracks {
		s := strings.TrimSpace(string(tr))
		if s == "" {
			continue
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return declRule{prop: prop, val: "none"}
	}
	return propDecl(prop, strings.Join(parts, " "))
}

// GridColsTracks sets grid-template-columns from typed GridTrack values joined by spaces.
func GridColsTracks(tracks ...GridTrack) Rule {
	return gridTrackRule("grid-template-columns", tracks)
}

// GridRowsTracks sets grid-template-rows from typed GridTrack values joined by spaces.
func GridRowsTracks(tracks ...GridTrack) Rule {
	return gridTrackRule("grid-template-rows", tracks)
}

// GridTemplateCols sets the grid-template-columns property to its argument.
func GridTemplateCols(v string) Rule { return propDecl("grid-template-columns", v) }

// GridTemplateRows sets the grid-template-rows property to its argument.
func GridTemplateRows(v string) Rule { return propDecl("grid-template-rows", v) }

// GridTemplateAreas sets the grid-template-areas property to its argument.
func GridTemplateAreas(v string) Rule { return propDecl("grid-template-areas", v) }

// GridCol sets the grid-column property to its argument.
func GridCol(v string) Rule { return propDecl("grid-column", v) }

// GridRow sets the grid-row property to its argument.
func GridRow(v string) Rule { return propDecl("grid-row", v) }

// GridArea sets the grid-area property to its argument.
func GridArea(v string) Rule { return propDecl("grid-area", v) }

// GridAutoFlow sets the grid-auto-flow property to its argument.
func GridAutoFlow(v string) Rule { return propDecl("grid-auto-flow", v) }

// GridAutoCols sets the grid-auto-columns property to its argument.
func GridAutoCols(v string) Rule { return propDecl("grid-auto-columns", v) }

// GridAutoRows sets the grid-auto-rows property to its argument.
func GridAutoRows(v string) Rule { return propDecl("grid-auto-rows", v) }

// PlaceItems sets the place-items property to its argument.
func PlaceItems(v string) Rule { return propDecl("place-items", v) }

// PlaceContent sets the place-content property to its argument.
func PlaceContent(v string) Rule { return propDecl("place-content", v) }

// PlaceSelf sets the place-self property to its argument.
func PlaceSelf(v string) Rule { return propDecl("place-self", v) }

// Sizing helpers.

// Width sets the width property to its argument.
func Width(v Length) Rule { return propDecl("width", string(v)) }

// WidthFull sets width to 100%.
func WidthFull() Rule { return declRule{prop: "width", val: "100%"} }

// MaxWidth sets the max-width property to its argument.
func MaxWidth(v Length) Rule { return propDecl("max-width", string(v)) }

// MinWidth sets the min-width property to its argument.
func MinWidth(v Length) Rule { return propDecl("min-width", string(v)) }

// Height sets the height property to its argument.
func Height(v Length) Rule { return propDecl("height", string(v)) }

// HeightFull sets height to 100%.
func HeightFull() Rule { return declRule{prop: "height", val: "100%"} }

// MinHeightScreen sets min-height to 100vh.
func MinHeightScreen() Rule { return declRule{prop: "min-height", val: "100vh"} }

// Spacing helpers.

// Padding sets the padding property to its argument.
func Padding(v Length) Rule { return propDecl("padding", string(v)) }

// PaddingTop sets the padding-top property to its argument.
func PaddingTop(v Length) Rule { return propDecl("padding-top", string(v)) }

// PaddingRight sets the padding-right property to its argument.
func PaddingRight(v Length) Rule { return propDecl("padding-right", string(v)) }

// PaddingBottom sets the padding-bottom property to its argument.
func PaddingBottom(v Length) Rule { return propDecl("padding-bottom", string(v)) }

// PaddingLeft sets the padding-left property to its argument.
func PaddingLeft(v Length) Rule { return propDecl("padding-left", string(v)) }

// PaddingX sets the left and right padding to v; v must be a valid CSS value.
func PaddingX(v Length) Rule {
	s := string(v)
	mustValidCSSValue(s)
	return multiDeclRule{decls: []declRule{
		{prop: "padding-left", val: s},
		{prop: "padding-right", val: s},
	}}
}

// PaddingY sets the top and bottom padding to v; v must be a valid CSS value.
func PaddingY(v Length) Rule {
	s := string(v)
	mustValidCSSValue(s)
	return multiDeclRule{decls: []declRule{
		{prop: "padding-top", val: s},
		{prop: "padding-bottom", val: s},
	}}
}

// Margin sets the margin property to its argument.
func Margin(v Length) Rule { return propDecl("margin", string(v)) }

// MarginX sets the left and right margin to v; v must be a valid CSS value.
func MarginX(v Length) Rule {
	s := string(v)
	mustValidCSSValue(s)
	return multiDeclRule{decls: []declRule{
		{prop: "margin-left", val: s},
		{prop: "margin-right", val: s},
	}}
}

// MarginY sets the top and bottom margin to v; v must be a valid CSS value.
func MarginY(v Length) Rule {
	s := string(v)
	mustValidCSSValue(s)
	return multiDeclRule{decls: []declRule{
		{prop: "margin-top", val: s},
		{prop: "margin-bottom", val: s},
	}}
}

// MarginAuto sets margin to auto.
func MarginAuto() Rule { return declRule{prop: "margin", val: "auto"} }

// Gap sets the gap property to its argument.
func Gap(v Length) Rule { return propDecl("gap", string(v)) }

// Typography helpers.

// FontSize sets the font-size property to its argument.
func FontSize(v Length) Rule { return propDecl("font-size", string(v)) }

// FontSizeXS sets font-size to 0.75rem.
func FontSizeXS() Rule { return declRule{prop: "font-size", val: "0.75rem"} }

// FontSizeSM sets font-size to 0.875rem.
func FontSizeSM() Rule { return declRule{prop: "font-size", val: "0.875rem"} }

// FontSizeBase sets font-size to 1rem.
func FontSizeBase() Rule { return declRule{prop: "font-size", val: "1rem"} }

// FontSizeLG sets font-size to 1.125rem.
func FontSizeLG() Rule { return declRule{prop: "font-size", val: "1.125rem"} }

// FontSizeXL sets font-size to 1.25rem.
func FontSizeXL() Rule { return declRule{prop: "font-size", val: "1.25rem"} }

// FontSize2XL sets font-size to 1.5rem.
func FontSize2XL() Rule { return declRule{prop: "font-size", val: "1.5rem"} }

// FontSize3XL sets font-size to 1.875rem.
func FontSize3XL() Rule { return declRule{prop: "font-size", val: "1.875rem"} }

// FontSize4XL sets font-size to 2.25rem.
func FontSize4XL() Rule { return declRule{prop: "font-size", val: "2.25rem"} }

// FontSize5XL sets font-size to 3rem.
func FontSize5XL() Rule { return declRule{prop: "font-size", val: "3rem"} }

// FontNormal sets font-weight to 400.
func FontNormal() Rule { return declRule{prop: "font-weight", val: "400"} }

// FontMedium sets font-weight to 500.
func FontMedium() Rule { return declRule{prop: "font-weight", val: "500"} }

// FontSemibold sets font-weight to 600.
func FontSemibold() Rule { return declRule{prop: "font-weight", val: "600"} }

// FontBold sets font-weight to 700.
func FontBold() Rule { return declRule{prop: "font-weight", val: "700"} }

// FontMono sets font-family to the system monospace stack.
func FontMono() Rule {
	return declRule{prop: "font-family", val: "ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace"}
}

// FontSans sets font-family to the system sans-serif stack.
func FontSans() Rule {
	return declRule{prop: "font-family", val: "ui-sans-serif,system-ui,-apple-system,sans-serif"}
}

// FontFamily sets the font-family CSS property (e.g. `"Inter", system-ui, sans-serif`).
func FontFamily(v string) Rule { return propDecl("font-family", v) }

// LineHeight sets the line-height property to its argument.
func LineHeight(v string) Rule { return propDecl("line-height", v) }

// TextAlign sets the text-align property to its argument.
func TextAlign(v string) Rule { return propDecl("text-align", v) }

// TextDecoration sets the text-decoration property to its argument.
func TextDecoration(v string) Rule { return propDecl("text-decoration", v) }

// Color, Background, Border, Radius, Shadow & Opacity helpers.
func Color(v string) Rule { return propDecl("color", v) }

// Bg sets the element's background. Plain colors and tokens emit
// "background-color"; CSS gradient values (linear-gradient, radial-gradient,
// conic-gradient, and repeating-* variants) emit "background" so browsers
// render them instead of dropping them.
func Bg(v string) Rule {
	if isCSSGradientValue(v) {
		return propDecl("background", v)
	}
	return propDecl("background-color", v)
}

// Background sets the shorthand background CSS property directly (useful for
// gradients, multi-layer backgrounds, or shorthand color + position values).
func Background(v string) Rule { return propDecl("background", v) }

// Border sets the border property to its argument.
func Border(v string) Rule { return propDecl("border", v) }

// BorderColor sets the border-color property to its argument.
func BorderColor(v string) Rule { return propDecl("border-color", v) }

// BorderWidth sets the border-width property to its argument.
func BorderWidth(v Length) Rule { return propDecl("border-width", string(v)) }

// Radius sets the border-radius property to its argument.
func Radius(v Length) Rule { return propDecl("border-radius", string(v)) }

// RadiusFull sets border-radius to 9999px.
func RadiusFull() Rule { return declRule{prop: "border-radius", val: "9999px"} }

// Shadow sets the box-shadow property to its argument.
func Shadow(v string) Rule { return propDecl("box-shadow", v) }

// Opacity sets opacity to v, formatted as a plain decimal.
func Opacity(v float64) Rule { return declRule{prop: "opacity", val: formatFloat(v)} }

// Interaction & Layout helpers.

// CursorPointer sets cursor to pointer.
func CursorPointer() Rule { return declRule{prop: "cursor", val: "pointer"} }

// CursorNotAllowed sets cursor to not-allowed.
func CursorNotAllowed() Rule { return declRule{prop: "cursor", val: "not-allowed"} }

// Position sets the position property to its argument.
func Position(v string) Rule { return propDecl("position", v) }

// Top sets the top property to its argument.
func Top(v Length) Rule { return propDecl("top", string(v)) }

// Right sets the right property to its argument.
func Right(v Length) Rule { return propDecl("right", string(v)) }

// Bottom sets the bottom property to its argument.
func Bottom(v Length) Rule { return propDecl("bottom", string(v)) }

// Left sets the left property to its argument.
func Left(v Length) Rule { return propDecl("left", string(v)) }

// InsetInlineStart sets inset-inline-start to its argument.
func InsetInlineStart(v Length) Rule { return propDecl("inset-inline-start", string(v)) }

// InsetInlineEnd sets inset-inline-end to its argument.
func InsetInlineEnd(v Length) Rule { return propDecl("inset-inline-end", string(v)) }

// InsetBlockStart sets inset-block-start to its argument.
func InsetBlockStart(v Length) Rule { return propDecl("inset-block-start", string(v)) }

// InsetBlockEnd sets inset-block-end to its argument.
func InsetBlockEnd(v Length) Rule { return propDecl("inset-block-end", string(v)) }

// ZIndex sets z-index to v.
func ZIndex(v int) Rule { return declRule{prop: "z-index", val: strconv.Itoa(v)} }

// Overflow sets the overflow property to its argument.
func Overflow(v string) Rule { return propDecl("overflow", v) }

// Transition sets the transition property to its argument.
func Transition(v string) Rule { return propDecl("transition", v) }

// Animation sets the animation property to its argument.
func Animation(v string) Rule { return propDecl("animation", v) }

// TransitionAll sets transition to all properties over 150 ms with the standard ease curve.
func TransitionAll() Rule {
	return declRule{prop: "transition", val: "all 150ms cubic-bezier(0.4,0,0.2,1)"}
}

// Transform sets the transform property to its argument.
func Transform(v string) Rule { return propDecl("transform", v) }

// SROnly hides an element visually while keeping it accessible to screen readers.
func SROnly() Rule {
	return multiDeclRule{decls: []declRule{
		{prop: "position", val: "absolute"},
		{prop: "width", val: "1px"},
		{prop: "height", val: "1px"},
		{prop: "padding", val: "0"},
		{prop: "margin", val: "-1px"},
		{prop: "overflow", val: "hidden"},
		{prop: "clip", val: "rect(0,0,0,0)"},
		{prop: "white-space", val: "nowrap"},
		{prop: "border-width", val: "0"},
	}}
}

// ViewTransitionName sets the CSS view-transition-name property.
func ViewTransitionName(name string) Rule { return propDecl("view-transition-name", name) }

// PointerEvents sets the pointer-events property to its argument.
func PointerEvents(v string) Rule { return propDecl("pointer-events", v) }

// UserSelect sets the user-select property to its argument.
func UserSelect(v string) Rule { return propDecl("user-select", v) }

// BoxSizing sets the box-sizing property to its argument.
func BoxSizing(v string) Rule { return propDecl("box-sizing", v) }

// ListStyle sets the list-style property to its argument.
func ListStyle(v string) Rule { return propDecl("list-style", v) }

// Outline sets the outline property to its argument.
func Outline(v string) Rule { return propDecl("outline", v) }

// OutlineOffset sets outline-offset to its argument.
func OutlineOffset(v Length) Rule { return propDecl("outline-offset", string(v)) }

// CustomProp declares a local custom property, for example
// CustomProp("--card-gap", "8px"). Why: name goes through ValidateVarName and
// the value through ValidateCSSValue, the same audit as every other typed
// declaration, so a widget no longer needs RawDecl just to set a variable.
// Read it back with Var(name).
func CustomProp(name, v string) Rule {
	mustValidVarName(name)
	mustValidCSSValue(v)
	return declRule{prop: name, val: v}
}

// WhiteSpace sets the white-space property to its argument.
func WhiteSpace(v string) Rule { return propDecl("white-space", v) }

// Logical sizing helpers.

// InlineSize sets inline-size to v.
func InlineSize(v Length) Rule { return propDecl("inline-size", string(v)) }

// BlockSize sets block-size to v.
func BlockSize(v Length) Rule { return propDecl("block-size", string(v)) }

// MinInlineSize sets min-inline-size to v.
func MinInlineSize(v Length) Rule { return propDecl("min-inline-size", string(v)) }

// MaxInlineSize sets max-inline-size to v.
func MaxInlineSize(v Length) Rule { return propDecl("max-inline-size", string(v)) }

// Logical padding and border helpers.

// PaddingBlockStart sets padding-block-start to v.
func PaddingBlockStart(v Length) Rule { return propDecl("padding-block-start", string(v)) }

// PaddingBlockEnd sets padding-block-end to v.
func PaddingBlockEnd(v Length) Rule { return propDecl("padding-block-end", string(v)) }

// PaddingInlineStart sets padding-inline-start to v.
func PaddingInlineStart(v Length) Rule { return propDecl("padding-inline-start", string(v)) }

// PaddingInlineEnd sets padding-inline-end to v.
func PaddingInlineEnd(v Length) Rule { return propDecl("padding-inline-end", string(v)) }

// BorderBlockStart sets border-block-start to its argument.
func BorderBlockStart(v string) Rule { return propDecl("border-block-start", v) }

// BorderBlockEnd sets border-block-end to its argument.
func BorderBlockEnd(v string) Rule { return propDecl("border-block-end", v) }

// BorderInlineStart sets border-inline-start to its argument.
func BorderInlineStart(v string) Rule { return propDecl("border-inline-start", v) }

// BorderInlineEnd sets border-inline-end to its argument.
func BorderInlineEnd(v string) Rule { return propDecl("border-inline-end", v) }

// Table and text-decoration helpers.

// BorderCollapse sets border-collapse to its argument.
func BorderCollapse(v string) Rule { return propDecl("border-collapse", v) }

// FontVariantNumeric sets font-variant-numeric to its argument.
func FontVariantNumeric(v string) Rule { return propDecl("font-variant-numeric", v) }

// VerticalAlign sets vertical-align to its argument.
func VerticalAlign(v string) Rule { return propDecl("vertical-align", v) }

// TextDecorationLine sets text-decoration-line to its argument.
func TextDecorationLine(v string) Rule { return propDecl("text-decoration-line", v) }

// TextDecorationColor sets text-decoration-color to its argument.
func TextDecorationColor(v string) Rule { return propDecl("text-decoration-color", v) }

// TextDecorationThickness sets text-decoration-thickness to v.
func TextDecorationThickness(v Length) Rule { return propDecl("text-decoration-thickness", string(v)) }

// TextUnderlineOffset sets text-underline-offset to v.
func TextUnderlineOffset(v Length) Rule { return propDecl("text-underline-offset", string(v)) }

// Flex and overflow helpers.

// Flex sets the flex shorthand property to its argument.
func Flex(v string) Rule { return propDecl("flex", v) }

// FlexShrink sets flex-shrink to its argument.
func FlexShrink(v string) Rule { return propDecl("flex-shrink", v) }

// FlexWrapValue sets flex-wrap to its argument (e.g. "nowrap", "wrap", "wrap-reverse").
func FlexWrapValue(v string) Rule { return propDecl("flex-wrap", v) }

// AlignItems sets align-items to its argument (e.g. "baseline", "end", "center").
func AlignItems(v string) Rule { return propDecl("align-items", v) }

// OverflowX sets overflow-x to its argument.
func OverflowX(v string) Rule { return propDecl("overflow-x", v) }

// OverflowY sets overflow-y to its argument.
func OverflowY(v string) Rule { return propDecl("overflow-y", v) }
