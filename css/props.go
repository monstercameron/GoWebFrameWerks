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
func DisplayFlex() Rule       { return declRule{prop: "display", val: "flex"} }
func DisplayGrid() Rule       { return declRule{prop: "display", val: "grid"} }
func DisplayBlock() Rule      { return declRule{prop: "display", val: "block"} }
func DisplayInlineFlex() Rule { return declRule{prop: "display", val: "inline-flex"} }
func DisplayNone() Rule       { return declRule{prop: "display", val: "none"} }

// Flexbox & Grid helpers.
func FlexRow() Rule        { return declRule{prop: "flex-direction", val: "row"} }
func FlexCol() Rule        { return declRule{prop: "flex-direction", val: "column"} }
func FlexWrap() Rule       { return declRule{prop: "flex-wrap", val: "wrap"} }
func Flex1() Rule          { return declRule{prop: "flex", val: "1 1 0%"} }
func ItemsCenter() Rule    { return declRule{prop: "align-items", val: "center"} }
func ItemsStart() Rule     { return declRule{prop: "align-items", val: "flex-start"} }
func ItemsEnd() Rule       { return declRule{prop: "align-items", val: "flex-end"} }
func JustifyCenter() Rule  { return declRule{prop: "justify-content", val: "center"} }
func JustifyBetween() Rule { return declRule{prop: "justify-content", val: "space-between"} }
func JustifyStart() Rule   { return declRule{prop: "justify-content", val: "flex-start"} }
func JustifyEnd() Rule     { return declRule{prop: "justify-content", val: "flex-end"} }
func GridCols(n int) Rule {
	if n < 1 {
		n = 1
	}
	return declRule{prop: "grid-template-columns", val: "repeat(" + strconv.Itoa(n) + ",minmax(0,1fr))"}
}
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

func GridTemplateCols(v string) Rule  { return propDecl("grid-template-columns", v) }
func GridTemplateRows(v string) Rule  { return propDecl("grid-template-rows", v) }
func GridTemplateAreas(v string) Rule { return propDecl("grid-template-areas", v) }
func GridCol(v string) Rule           { return propDecl("grid-column", v) }
func GridRow(v string) Rule           { return propDecl("grid-row", v) }
func GridArea(v string) Rule          { return propDecl("grid-area", v) }
func GridAutoFlow(v string) Rule      { return propDecl("grid-auto-flow", v) }
func GridAutoCols(v string) Rule      { return propDecl("grid-auto-columns", v) }
func GridAutoRows(v string) Rule      { return propDecl("grid-auto-rows", v) }
func PlaceItems(v string) Rule        { return propDecl("place-items", v) }
func PlaceContent(v string) Rule      { return propDecl("place-content", v) }
func PlaceSelf(v string) Rule         { return propDecl("place-self", v) }

// Sizing helpers.
func Width(v Length) Rule    { return propDecl("width", string(v)) }
func WidthFull() Rule        { return declRule{prop: "width", val: "100%"} }
func MaxWidth(v Length) Rule { return propDecl("max-width", string(v)) }
func MinWidth(v Length) Rule { return propDecl("min-width", string(v)) }
func Height(v Length) Rule   { return propDecl("height", string(v)) }
func HeightFull() Rule       { return declRule{prop: "height", val: "100%"} }
func MinHeightScreen() Rule  { return declRule{prop: "min-height", val: "100vh"} }

// Spacing helpers.
func Padding(v Length) Rule       { return propDecl("padding", string(v)) }
func PaddingTop(v Length) Rule    { return propDecl("padding-top", string(v)) }
func PaddingRight(v Length) Rule  { return propDecl("padding-right", string(v)) }
func PaddingBottom(v Length) Rule { return propDecl("padding-bottom", string(v)) }
func PaddingLeft(v Length) Rule   { return propDecl("padding-left", string(v)) }

func PaddingX(v Length) Rule {
	s := string(v)
	mustValidCSSValue(s)
	return multiDeclRule{decls: []declRule{
		{prop: "padding-left", val: s},
		{prop: "padding-right", val: s},
	}}
}

func PaddingY(v Length) Rule {
	s := string(v)
	mustValidCSSValue(s)
	return multiDeclRule{decls: []declRule{
		{prop: "padding-top", val: s},
		{prop: "padding-bottom", val: s},
	}}
}

func Margin(v Length) Rule { return propDecl("margin", string(v)) }

func MarginX(v Length) Rule {
	s := string(v)
	mustValidCSSValue(s)
	return multiDeclRule{decls: []declRule{
		{prop: "margin-left", val: s},
		{prop: "margin-right", val: s},
	}}
}

func MarginY(v Length) Rule {
	s := string(v)
	mustValidCSSValue(s)
	return multiDeclRule{decls: []declRule{
		{prop: "margin-top", val: s},
		{prop: "margin-bottom", val: s},
	}}
}

func MarginAuto() Rule  { return declRule{prop: "margin", val: "auto"} }
func Gap(v Length) Rule { return propDecl("gap", string(v)) }

// Typography helpers.
func FontSize(v Length) Rule { return propDecl("font-size", string(v)) }
func FontSizeXS() Rule       { return declRule{prop: "font-size", val: "0.75rem"} }
func FontSizeSM() Rule       { return declRule{prop: "font-size", val: "0.875rem"} }
func FontSizeBase() Rule     { return declRule{prop: "font-size", val: "1rem"} }
func FontSizeLG() Rule       { return declRule{prop: "font-size", val: "1.125rem"} }
func FontSizeXL() Rule       { return declRule{prop: "font-size", val: "1.25rem"} }
func FontSize2XL() Rule      { return declRule{prop: "font-size", val: "1.5rem"} }
func FontSize3XL() Rule      { return declRule{prop: "font-size", val: "1.875rem"} }
func FontSize4XL() Rule      { return declRule{prop: "font-size", val: "2.25rem"} }
func FontSize5XL() Rule      { return declRule{prop: "font-size", val: "3rem"} }
func FontNormal() Rule       { return declRule{prop: "font-weight", val: "400"} }
func FontMedium() Rule       { return declRule{prop: "font-weight", val: "500"} }
func FontSemibold() Rule     { return declRule{prop: "font-weight", val: "600"} }
func FontBold() Rule         { return declRule{prop: "font-weight", val: "700"} }
func FontMono() Rule {
	return declRule{prop: "font-family", val: "ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace"}
}
func FontSans() Rule {
	return declRule{prop: "font-family", val: "ui-sans-serif,system-ui,-apple-system,sans-serif"}
}

// FontFamily sets the font-family CSS property (e.g. `"Inter", system-ui, sans-serif`).
func FontFamily(v string) Rule     { return propDecl("font-family", v) }
func LineHeight(v string) Rule     { return propDecl("line-height", v) }
func TextAlign(v string) Rule      { return propDecl("text-align", v) }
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
func Background(v string) Rule  { return propDecl("background", v) }
func Border(v string) Rule      { return propDecl("border", v) }
func BorderColor(v string) Rule { return propDecl("border-color", v) }
func BorderWidth(v Length) Rule { return propDecl("border-width", string(v)) }
func Radius(v Length) Rule      { return propDecl("border-radius", string(v)) }
func RadiusFull() Rule          { return declRule{prop: "border-radius", val: "9999px"} }
func Shadow(v string) Rule      { return propDecl("box-shadow", v) }
func Opacity(v float64) Rule    { return declRule{prop: "opacity", val: formatFloat(v)} }

// Interaction & Layout helpers.
func CursorPointer() Rule      { return declRule{prop: "cursor", val: "pointer"} }
func CursorNotAllowed() Rule   { return declRule{prop: "cursor", val: "not-allowed"} }
func Position(v string) Rule   { return propDecl("position", v) }
func Top(v Length) Rule        { return propDecl("top", string(v)) }
func Right(v Length) Rule      { return propDecl("right", string(v)) }
func Bottom(v Length) Rule     { return propDecl("bottom", string(v)) }
func Left(v Length) Rule       { return propDecl("left", string(v)) }
func ZIndex(v int) Rule        { return declRule{prop: "z-index", val: strconv.Itoa(v)} }
func Overflow(v string) Rule   { return propDecl("overflow", v) }
func Transition(v string) Rule { return propDecl("transition", v) }
func TransitionAll() Rule {
	return declRule{prop: "transition", val: "all 150ms cubic-bezier(0.4,0,0.2,1)"}
}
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
func PointerEvents(v string) Rule         { return propDecl("pointer-events", v) }
func UserSelect(v string) Rule            { return propDecl("user-select", v) }
func BoxSizing(v string) Rule             { return propDecl("box-sizing", v) }
func ListStyle(v string) Rule             { return propDecl("list-style", v) }
func Outline(v string) Rule               { return propDecl("outline", v) }
func WhiteSpace(v string) Rule            { return propDecl("white-space", v) }
