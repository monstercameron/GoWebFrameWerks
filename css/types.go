package css

import "github.com/monstercameron/GoWebFrameWerks/internal/view"

// Length represents a typed CSS length or custom-property reference.
type Length string

const (
	// Zero represents the unitless CSS length 0.
	Zero Length = "0"
	// Auto represents the CSS keyword auto.
	Auto Length = "auto"
	// Full represents 100%.
	Full Length = "100%"
)

// Px returns a pixel Length (e.g. "16px").
func Px(v float64) Length { return Length(formatFloat(v) + "px") }

// Rem returns a root-em Length (e.g. "1.5rem").
func Rem(v float64) Length { return Length(formatFloat(v) + "rem") }

// Pct returns a percentage Length (e.g. "50%").
func Pct(v float64) Length { return Length(formatFloat(v) + "%") }

// Em returns an em Length (e.g. "1.2em").
func Em(v float64) Length { return Length(formatFloat(v) + "em") }

// Vw returns a viewport-width Length (e.g. "100vw").
func Vw(v float64) Length { return Length(formatFloat(v) + "vw") }

// Vh returns a viewport-height Length (e.g. "100vh").
func Vh(v float64) Length { return Length(formatFloat(v) + "vh") }

// Var returns a CSS custom property reference Length (e.g. "var(--gap)").
// It panics with errcode.SecRawCSSEscape if name does not match ^--[a-zA-Z0-9_-]+$.
func Var(name string) Length {
	mustValidVarName(name)
	return Length("var(" + name + ")")
}

// Calc wraps a CSS calc(...) expression after validating it against CSS injection.
func Calc(expr string) Length {
	mustValidCSSValue(expr)
	return Length("calc(" + expr + ")")
}

// Rule is the sealed interface implemented by CSS declarations, variant blocks,
// and compiled Sheets. It embeds view.StyleItem (h.Item) so bare css.Rule
// values can be passed directly as element items and merged identically to
// css.Style(...).
type Rule interface {
	view.StyleItem
	cssRule()
}

// Sheet is a compiled static CSS sheet that implements both view.StyleItem (h.Item)
// and Rule so it can be attached to elements or composed into other css.Style calls.
type Sheet interface {
	view.StyleItem
	Rule
	ClassName() string
}

// GlobalRule is the sealed interface implemented by global stylesheet rules
// such as Reset, RootVars, Theme, FontFace, ImportLayered, and Keyframes.
type GlobalRule interface {
	globalRule()
}

// VarDecl defines a CSS custom property name/value pair for RootVars or Theme.
type VarDecl struct {
	Name  string
	Value string
}

// FontFaceDef configures an @font-face global rule.
type FontFaceDef struct {
	Family       string
	Src          string
	Weight       string
	Style        string
	Display      string
	UnicodeRange string
}

// KeyframeStop defines a single stop inside css.Keyframes.
type KeyframeStop struct {
	Offset string
	Rules  []Rule
}
